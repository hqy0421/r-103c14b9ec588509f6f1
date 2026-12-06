// Package workroom keeps a compiled job and its live loom position together.
package workroom

import (
	"errors"
	"fmt"
	"slices"
	"sync"

	"ribbonrelay/internal/band"
	"ribbonrelay/internal/proof"
	"ribbonrelay/internal/weave"
)

const MaxBatch = 64
const MaxSessions = 64

var (
	ErrMissing  = errors.New("work order not found")
	ErrCursor   = errors.New("work order cursor changed")
	ErrCapacity = errors.New("workroom is full")
)

type Status struct {
	ID         string         `json:"id"`
	Cursor     int            `json:"cursor"`
	Total      int            `json:"total"`
	Complete   bool           `json:"complete"`
	Position   proof.Position `json:"position"`
	OpenFloats []proof.Float  `json:"open_floats"`
}

type Batch struct {
	Status Status       `json:"status"`
	Steps  []weave.Step `json:"steps"`
	Proof  proof.Report `json:"proof"`
}

type Transcript struct {
	Status Status       `json:"status"`
	Offset int          `json:"offset"`
	Steps  []weave.Step `json:"steps"`
}

type order struct {
	target weave.Job
	plan   weave.Plan
	loom   *proof.Loom
	cursor int

	// bandSpec and bandSpans are set for segmented ribbon orders. When set,
	// batch proof compares against segment-local phases and annotates every
	// difference with its segment and local pick.
	bandSpec  *band.Spec
	bandSpans []band.Span
}

type Room struct {
	mu     sync.Mutex
	orders map[string]*order
}

func New() *Room { return &Room{orders: make(map[string]*order)} }

func (r *Room) Open(target weave.Job) (Status, error) {
	plan, err := weave.Compile(target)
	if err != nil {
		return Status{}, err
	}
	loom, err := proof.New(plan.Header, target.FloatLimit)
	if err != nil {
		return Status{}, err
	}
	target.Chart.Warp = slices.Clone(target.Chart.Warp)
	target.Chart.Weft = slices.Clone(target.Chart.Weft)
	target.Chart.Rows = slices.Clone(target.Chart.Rows)

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.orders) == MaxSessions {
		return Status{}, ErrCapacity
	}
	id := fmt.Sprintf("band-%d", len(r.orders)+1)
	o := &order{target: target, plan: plan, loom: loom}
	r.orders[id] = o
	return o.status(id), nil
}

// OpenBand opens a segmented ribbon order. The compiled plan is a continuous
// pick stream just like a plain order; segment metadata only changes how batch
// proof locates deviations.
func (r *Room) OpenBand(spec band.Spec) (Status, band.Plan, error) {
	spec = band.Clone(spec)
	plan, err := band.Compile(spec)
	if err != nil {
		return Status{}, band.Plan{}, err
	}
	loom, err := proof.New(plan.Header, spec.FloatLimit)
	if err != nil {
		return Status{}, band.Plan{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.orders) == MaxSessions {
		return Status{}, band.Plan{}, ErrCapacity
	}
	id := fmt.Sprintf("band-%d", len(r.orders)+1)
	o := &order{
		target:    weave.Job{Chart: spec.Segments[0].Chart, Window: plan.Header.Window, StartSide: spec.StartSide, FloatLimit: spec.FloatLimit},
		plan:      plan.Plan,
		loom:      loom,
		bandSpec:  &spec,
		bandSpans: plan.Segments,
	}
	r.orders[id] = o
	return o.status(id), plan, nil
}

func (r *Room) Read(id string) (Status, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o := r.orders[id]
	if o == nil {
		return Status{}, ErrMissing
	}
	return o.status(id), nil
}

func (r *Room) Advance(id string, cursor, count int) (Batch, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o := r.orders[id]
	if o == nil {
		return Batch{}, ErrMissing
	}
	if cursor != o.cursor {
		return Batch{}, fmt.Errorf("%w; current cursor is %d", ErrCursor, o.cursor)
	}
	if count < 1 || count > MaxBatch || count > len(o.plan.Steps)-cursor {
		return Batch{}, fmt.Errorf("invalid batch count or insufficient picks remaining")
	}

	candidate := o.loom.Clone()
	steps := o.plan.Steps[cursor : cursor+count]
	report := proof.Report{
		Rows: make([]proof.Row, 0, count), Differences: []proof.Difference{}, Floats: []proof.Float{},
	}
	for _, step := range steps {
		row, closed, err := candidate.Apply(step)
		if err != nil {
			return Batch{}, err
		}
		report.Rows = append(report.Rows, row)
		var differences []proof.Difference
		if o.bandSpec != nil {
			differences = band.CompareRow(*o.bandSpec, o.bandSpans, row)
			for i := range differences {
				ref, ok := band.Locate(o.bandSpans, o.bandSpec.Window.FirstPick, differences[i].Pick)
				if !ok {
					return Batch{}, fmt.Errorf("pick %d lies outside the band segments", differences[i].Pick)
				}
				segmentRef := ref
				differences[i].Segment = &segmentRef
			}
		} else {
			differences = proof.Compare(o.target.Chart, o.target.Window.Left, row)
		}
		report.Differences = append(report.Differences, differences...)
		report.Floats = append(report.Floats, closed...)
	}

	o.loom = candidate
	o.cursor += count
	status := o.status(id)
	if status.Complete {
		for _, span := range o.loom.OpenFloats() {
			span.Open = false
			report.Floats = append(report.Floats, span)
		}
	}
	return Batch{Status: status, Steps: copySteps(steps), Proof: report}, nil
}

func (r *Room) Transcript(id string, offset, limit int) (Transcript, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o := r.orders[id]
	if o == nil {
		return Transcript{}, ErrMissing
	}
	if offset < 0 || offset > o.cursor || limit < 1 || limit > MaxBatch {
		return Transcript{}, fmt.Errorf("invalid transcript offset or limit")
	}
	return Transcript{
		Status: o.status(id), Offset: offset,
		Steps: copySteps(o.plan.Steps[offset:min(offset+limit, o.cursor)]),
	}, nil
}

func (o *order) status(id string) Status {
	complete := o.cursor == len(o.plan.Steps)
	openFloats := []proof.Float{}
	if !complete {
		openFloats = o.loom.OpenFloats()
	}
	return Status{
		ID: id, Cursor: o.cursor, Total: len(o.plan.Steps), Complete: complete,
		Position: o.loom.Position(), OpenFloats: openFloats,
	}
}

func copySteps(steps []weave.Step) []weave.Step {
	out := make([]weave.Step, len(steps))
	for i, step := range steps {
		step.Raise = slices.Clone(step.Raise)
		step.Lower = slices.Clone(step.Lower)
		out[i] = step
	}
	return out
}
