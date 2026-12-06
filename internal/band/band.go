// Package band compiles a segmented order ribbon: a one-off leader pattern
// (引线纹) spliced before a repeated flower block (重复花段), and a one-off
// finishing mark (收尾标记) spliced after the requested number of flowers.
//
// All segments share one warp window and one shuttle. Compilation is continuous
// across segment boundaries: the lifted-warp state and the shuttle side carry
// over, so the first pick of a new segment only emits the raise/lower changes
// against the previous segment's final shed. Each segment's pattern phase is
// local to that segment (its first pick is phase zero), which keeps the first
// flower's fixed weft colors unchanged when the leader length is adjusted.
package band

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"ribbonrelay/internal/draft"
	"ribbonrelay/internal/proof"
	"ribbonrelay/internal/weave"
)

const MaxSegments = 8

// Kind names the role of a segment in an order ribbon.
type Kind string

const (
	// LeaderKind is the 引线纹 spliced once before the repeated flower block.
	// Its pick count is the order's variable leader length.
	LeaderKind Kind = "leader"
	// FlowerKind is the 重复花段 woven Flowers times, each flower using
	// FlowerPicks picks (defaulting to the chart tile height).
	FlowerKind Kind = "flower"
	// MarkerKind is the 收尾标记 spliced once after the flowers.
	MarkerKind Kind = "marker"
	// SectionKind is a plain additional block with an explicit pick count.
	SectionKind Kind = "section"
)

func (k Kind) Valid() bool {
	switch k {
	case LeaderKind, FlowerKind, MarkerKind, SectionKind:
		return true
	default:
		return false
	}
}

// NormalizeKind accepts the canonical English tokens and the Chinese role names
// used in the workshop brief.
func NormalizeKind(raw string) (Kind, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(LeaderKind), "lead", "leader-pattern", "引线", "引线纹", "引线段", "引线花":
		return LeaderKind, nil
	case string(FlowerKind), "repeat", "repeated", "bloom", "花", "花朵", "花段", "主花", "重复花段", "花稿":
		return FlowerKind, nil
	case string(MarkerKind), "mark", "finish", "finisher", "ending", "收尾", "收尾标记", "收尾段", "尾标记":
		return MarkerKind, nil
	case string(SectionKind), "segment", "block", "段", "花段块":
		return SectionKind, nil
	case "":
		return "", fmt.Errorf("segment kind is required (leader, flower, or marker)")
	default:
		return "", fmt.Errorf("segment kind %q must be leader, flower, marker, or section", raw)
	}
}

func kindLabel(k Kind) string {
	switch k {
	case LeaderKind:
		return "引线纹"
	case FlowerKind:
		return "重复花段"
	case MarkerKind:
		return "收尾标记"
	default:
		return "花段"
	}
}

// Segment is one pattern block of the ribbon.
type Segment struct {
	// Name is the optional operator-facing segment name. When empty the role
	// label (引线纹 / 重复花段 / 收尾标记) is used.
	Name string `json:"name,omitempty"`
	// Kind is leader, flower, marker, or section (Chinese aliases accepted).
	Kind Kind `json:"kind"`
	// Chart supplies the segment's weft cycle and U/D interlacement tile.
	// Its Warp cycle is optional when Spec.Warp is set because the warp ends
	// are fixed for the whole ribbon.
	Chart draft.Chart `json:"chart"`
	// Picks is the explicit length for leader/marker/section blocks, or the
	// total length of a flower block when Flowers is zero.
	Picks int `json:"picks,omitempty"`
	// Flowers is the number of flower copies to weave for a flower segment.
	Flowers int `json:"flowers,omitempty"`
	// FlowerPicks is the pick count of one flower; zero means len(Chart.Rows).
	FlowerPicks int `json:"flower_picks,omitempty"`
}

// EffectiveFlowerPicks reports the per-flower length actually used.
func (s Segment) EffectiveFlowerPicks() int {
	if s.FlowerPicks > 0 {
		return s.FlowerPicks
	}
	return len(s.Chart.Rows)
}

// Length resolves the number of picks this segment contributes.
func (s Segment) Length() (int, error) {
	switch s.Kind {
	case FlowerKind:
		if s.Flowers > 0 {
			per := s.EffectiveFlowerPicks()
			if per < 1 || per > draft.MaxPicks {
				return 0, fmt.Errorf("flower segment %q has an invalid picks-per-flower", s.Name)
			}
			if s.Flowers > draft.MaxPicks {
				return 0, fmt.Errorf("flower segment %q requests too many flowers", s.Name)
			}
			total := s.Flowers * per
			if total > draft.MaxPicks {
				return 0, fmt.Errorf("flower segment %q exceeds the %d-pick limit", s.Name, draft.MaxPicks)
			}
			return total, nil
		}
		if s.Picks > 0 {
			return s.Picks, nil
		}
		return 0, fmt.Errorf("flower segment %q needs flowers or an explicit pick count", s.Name)
	default:
		if s.Picks < 1 || s.Picks > draft.MaxPicks {
			return 0, fmt.Errorf("segment %q must have between 1 and %d picks", s.Name, draft.MaxPicks)
		}
		return s.Picks, nil
	}
}

// Spec is the complete segmented order. Window.Picks is ignored: the ribbon
// length is the sum of the segment lengths. Window.FirstPick is the absolute
// coordinate of the band's first pick; segment phases restart at zero.
type Spec struct {
	Window     draft.Window `json:"window"`
	StartSide  weave.Side   `json:"start_side"`
	FloatLimit int          `json:"float_limit"`
	// Warp is the shared warp color cycle for the whole ribbon. When empty
	// the first segment chart's warp cycle is used.
	Warp     []string  `json:"warp,omitempty"`
	Segments []Segment `json:"segments"`
}

// Clone returns a deep copy so an opened order keeps its own specification.
func Clone(spec Spec) Spec {
	out := spec
	out.Warp = slices.Clone(spec.Warp)
	out.Segments = slices.Clone(spec.Segments)
	for i := range out.Segments {
		chart := out.Segments[i].Chart
		chart.Warp = slices.Clone(chart.Warp)
		chart.Weft = slices.Clone(chart.Weft)
		chart.Rows = slices.Clone(chart.Rows)
		out.Segments[i].Chart = chart
	}
	return out
}

// ResolveWarp returns the shared warp color cycle.
func ResolveWarp(spec Spec) []string {
	if len(spec.Warp) > 0 {
		return spec.Warp
	}
	return spec.Segments[0].Chart.Warp
}

func normalizeSegment(seg Segment, index int) (Segment, error) {
	kind, err := NormalizeKind(string(seg.Kind))
	if err != nil {
		return Segment{}, fmt.Errorf("segment %d: %w", index+1, err)
	}
	seg.Kind = kind
	seg.Name = strings.TrimSpace(seg.Name)
	if !utf8.ValidString(seg.Name) || len(seg.Name) > 48 {
		return Segment{}, fmt.Errorf("segment %d name must be a valid name of at most 48 bytes", index+1)
	}
	if seg.Name == "" {
		seg.Name = kindLabel(kind)
	}
	return seg, nil
}

// Validate checks the whole segmented order without mutating it.
func (spec Spec) Validate() error {
	w := spec.Window
	switch {
	case w.Left < -draft.MaxCoordinate || w.Left > draft.MaxCoordinate:
		return fmt.Errorf("left end lies outside the coordinate range")
	case w.Width < 1 || w.Width > draft.MaxWidth || w.Right() > draft.MaxCoordinate:
		return fmt.Errorf("invalid warp width or right end")
	case w.FirstPick < -draft.MaxCoordinate || w.FirstPick > draft.MaxCoordinate:
		return fmt.Errorf("first pick lies outside the coordinate range")
	}
	if err := weave.ValidateFloatLimit(spec.FloatLimit); err != nil {
		return err
	}
	if !spec.StartSide.Valid() {
		return fmt.Errorf("start_side must be left or right")
	}
	if len(spec.Warp) > 0 {
		if err := draft.ValidateColors("warp", spec.Warp); err != nil {
			return err
		}
	}
	if len(spec.Segments) < 1 || len(spec.Segments) > MaxSegments {
		return fmt.Errorf("band must contain 1 to %d segments", MaxSegments)
	}

	counts := map[Kind]int{}
	lastRank := -1
	total := 0
	for i, original := range spec.Segments {
		seg, err := normalizeSegment(original, i)
		if err != nil {
			return err
		}
		if err := validateSegmentChart(seg, len(spec.Warp) > 0); err != nil {
			return fmt.Errorf("segment %d (%s): %w", i+1, seg.Name, err)
		}
		length, err := seg.Length()
		if err != nil {
			return err
		}
		total += length
		if total > draft.MaxPicks {
			return fmt.Errorf("band totals %d picks, which exceeds the %d-pick limit", total, draft.MaxPicks)
		}
		switch seg.Kind {
		case LeaderKind, FlowerKind, MarkerKind:
			counts[seg.Kind]++
			rank := map[Kind]int{LeaderKind: 0, FlowerKind: 1, MarkerKind: 2}[seg.Kind]
			if rank < lastRank {
				return fmt.Errorf("segment %d (%s) is out of order: leader, flower and marker must appear in that sequence", i+1, seg.Name)
			}
			lastRank = rank
		}
	}
	for kind, count := range counts {
		if count > 1 {
			return fmt.Errorf("a band may splice at most one %s segment (%s)", kindLabel(kind), kind)
		}
	}
	if len(spec.Warp) == 0 {
		for _, seg := range spec.Segments {
			if len(seg.Chart.Warp) > 0 {
				return nil
			}
		}
		return fmt.Errorf("band needs a shared warp color cycle or a warp cycle on the first segment")
	}
	return nil
}

func validateSegmentChart(seg Segment, sharedWarp bool) error {
	c := seg.Chart
	if sharedWarp {
		if len(c.Warp) > 0 {
			if err := draft.ValidateColors("warp", c.Warp); err != nil {
				return err
			}
		}
	} else if err := draft.ValidateColors("warp", c.Warp); err != nil {
		return err
	}
	if err := draft.ValidateColors("weft", c.Weft); err != nil {
		return err
	}
	if len(c.Rows) < 1 || len(c.Rows) > draft.MaxTile || len(c.Rows[0]) < 1 || len(c.Rows[0]) > draft.MaxTile {
		return fmt.Errorf("interlacement tile must be between 1x1 and %dx%d", draft.MaxTile, draft.MaxTile)
	}
	width := len(c.Rows[0])
	for row, marks := range c.Rows {
		if len(marks) != width || strings.Trim(marks, "UD") != "" {
			return fmt.Errorf("interlacement row %d must contain %d U/D marks", row, width)
		}
	}
	return nil
}

// Span records where one segment sits in the compiled absolute pick axis.
type Span struct {
	Index       int    `json:"index"`
	Name        string `json:"name"`
	Kind        Kind   `json:"kind"`
	FirstPick   int    `json:"first_pick"`
	LastPick    int    `json:"last_pick"`
	FirstOffset int    `json:"first_offset"`
	Picks       int    `json:"picks"`
	Flowers     int    `json:"flowers,omitempty"`
	FlowerPicks int    `json:"flower_picks,omitempty"`
}

// Plan is the continuous woven plan plus the segment map used by the proof.
type Plan struct {
	weave.Plan
	Segments []Span `json:"segments"`
}

// Compile builds the continuous pick plan for a segmented order.
func Compile(spec Spec) (Plan, error) {
	if err := spec.Validate(); err != nil {
		return Plan{}, err
	}
	w := spec.Window
	warpCycle := ResolveWarp(spec)
	warp := make([]string, w.Width)
	for i := range warp {
		warp[i] = warpCycle[draft.Wrap(w.Left+i, len(warpCycle))]
	}

	normalized := make([]Segment, len(spec.Segments))
	lengths := make([]int, len(spec.Segments))
	total := 0
	for i, original := range spec.Segments {
		seg, err := normalizeSegment(original, i)
		if err != nil {
			return Plan{}, err
		}
		length, err := seg.Length()
		if err != nil {
			return Plan{}, err
		}
		normalized[i] = seg
		lengths[i] = length
		total += length
	}

	plan := Plan{
		Plan: weave.Plan{
			Header: weave.Header{
				Window:    draft.Window{Left: w.Left, Width: w.Width, FirstPick: w.FirstPick, Picks: total},
				Warp:      warp,
				StartSide: spec.StartSide,
			},
			Steps: make([]weave.Step, 0, total),
		},
		Segments: make([]Span, 0, len(normalized)),
	}

	raised := make([]bool, w.Width)
	side := spec.StartSide
	offset := 0
	for i, seg := range normalized {
		length := lengths[i]
		span := Span{
			Index:       i,
			Name:        seg.Name,
			Kind:        seg.Kind,
			FirstPick:   w.FirstPick + offset,
			LastPick:    w.FirstPick + offset + length - 1,
			FirstOffset: offset,
			Picks:       length,
			Flowers:     seg.Flowers,
		}
		if seg.Kind == FlowerKind && seg.Flowers > 0 {
			span.FlowerPicks = seg.EffectiveFlowerPicks()
		}
		for k := 0; k < length; k++ {
			pick := w.FirstPick + offset + k
			step := weave.Step{
				Pick:  pick,
				From:  side,
				To:    side.Opposite(),
				Weft:  seg.Chart.WeftAt(k),
				Raise: []int{},
				Lower: []int{},
			}
			for j, wasRaised := range raised {
				end := w.Left + j
				isRaised := seg.Chart.LiftAt(k, end)
				switch {
				case isRaised && !wasRaised:
					step.Raise = append(step.Raise, end)
				case !isRaised && wasRaised:
					step.Lower = append(step.Lower, end)
				}
				raised[j] = isRaised
			}
			plan.Steps = append(plan.Steps, step)
			side = step.To
		}
		plan.Segments = append(plan.Segments, span)
		offset += length
	}
	return plan, nil
}

// Locate maps an absolute pick to its segment-local coordinates.
func Locate(spans []Span, firstPick, pick int) (proof.SegmentRef, bool) {
	offset := pick - firstPick
	for _, span := range spans {
		if offset >= span.FirstOffset && offset < span.FirstOffset+span.Picks {
			local := offset - span.FirstOffset
			ref := proof.SegmentRef{
				Index: span.Index, Name: span.Name, Kind: string(span.Kind), Pick: local,
			}
			if span.Kind == FlowerKind && span.Flowers > 0 && span.FlowerPicks > 0 {
				ref.FlowerIndex = local / span.FlowerPicks
				ref.FlowerPick = local % span.FlowerPicks
			}
			return ref, true
		}
	}
	return proof.SegmentRef{}, false
}

// CompareRow compares one replayed row against the segment-local expected face.
// The returned differences are not yet annotated with segment coordinates;
// Inspect and the workroom locator attach them.
func CompareRow(spec Spec, spans []Span, row proof.Row) []proof.Difference {
	ref, ok := Locate(spans, spec.Window.FirstPick, row.Pick)
	if !ok {
		return []proof.Difference{}
	}
	seg := spec.Segments[ref.Index]
	warpCycle := ResolveWarp(spec)
	out := make([]proof.Difference, 0, len(row.Cells))
	for i, cell := range row.Cells {
		end := spec.Window.Left + i
		raised := seg.Chart.LiftAt(ref.Pick, end)
		expected := draft.Cell{Raised: raised}
		if raised {
			expected.Color = warpCycle[draft.Wrap(end, len(warpCycle))]
		} else {
			expected.Color = seg.Chart.WeftAt(ref.Pick)
		}
		if cell != expected {
			out = append(out, proof.Difference{
				Pick: row.Pick, End: end, Expected: expected, Actual: cell,
			})
		}
	}
	return out
}

// SegmentReport groups the deviations found inside one segment.
type SegmentReport struct {
	Span
	Differences []proof.Difference `json:"differences"`
}

// Report is the segment-aware proof: the independently replayed rows and
// floats plus every deviation annotated with its segment and local pick.
type Report struct {
	Rows        []proof.Row        `json:"rows"`
	Differences []proof.Difference `json:"differences"`
	Floats      []proof.Float      `json:"floats"`
	Segments    []SegmentReport    `json:"segments"`
}

// Inspect replays an observed continuous plan with the independent loom and
// compares it against the segment-local target. Observed is normally the plan
// returned by Compile, but any plan covering the same window may be supplied.
func Inspect(spec Spec, observed weave.Plan) (Report, error) {
	if err := spec.Validate(); err != nil {
		return Report{}, err
	}
	target, err := Compile(spec)
	if err != nil {
		return Report{}, err
	}
	if observed.Header.Window != target.Header.Window || len(observed.Steps) != len(target.Steps) {
		return Report{}, fmt.Errorf("observed band plan must cover exactly the band window")
	}
	loom, err := proof.New(observed.Header, spec.FloatLimit)
	if err != nil {
		return Report{}, err
	}
	report := Report{
		Rows:        make([]proof.Row, 0, len(target.Steps)),
		Differences: []proof.Difference{},
		Floats:      []proof.Float{},
		Segments:    make([]SegmentReport, len(target.Segments)),
	}
	for i := range report.Segments {
		report.Segments[i] = SegmentReport{Span: target.Segments[i], Differences: []proof.Difference{}}
	}
	for _, step := range observed.Steps {
		row, closed, err := loom.Apply(step)
		if err != nil {
			return Report{}, err
		}
		report.Rows = append(report.Rows, row)
		diffs := CompareRow(spec, target.Segments, row)
		for i := range diffs {
			ref, ok := Locate(target.Segments, spec.Window.FirstPick, diffs[i].Pick)
			if !ok {
				return Report{}, fmt.Errorf("pick %d is outside the band segments", diffs[i].Pick)
			}
			segmentRef := ref
			diffs[i].Segment = &segmentRef
			report.Differences = append(report.Differences, diffs[i])
			report.Segments[ref.Index].Differences = append(report.Segments[ref.Index].Differences, diffs[i])
		}
		report.Floats = append(report.Floats, closed...)
	}
	for _, span := range loom.OpenFloats() {
		span.Open = false
		report.Floats = append(report.Floats, span)
	}
	return report, nil
}

// UnmarshalJSON accepts both the canonical {"segments":[...]} shape and the
// workshop shorthand {"leader":{...},"flower":{...},"flowers":N,"marker":{...}}.
func (spec *Spec) UnmarshalJSON(data []byte) error {
	type canonical Spec
	wire := struct {
		*canonical
		Leader      *Segment `json:"leader"`
		Lead        *Segment `json:"lead"`
		Flower      *Segment `json:"flower"`
		Marker      *Segment `json:"marker"`
		Finisher    *Segment `json:"finisher"`
		Mark        *Segment `json:"mark"`
		Flowers     int      `json:"flowers"`
		FlowerPicks int      `json:"flower_picks"`
	}{
		canonical: (*canonical)(spec),
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return fmt.Errorf("band spec must contain one JSON value")
	}
	if len(spec.Segments) != 0 {
		return nil
	}
	segments := make([]Segment, 0, 3)
	if wire.Leader != nil || wire.Lead != nil {
		seg := derefSegment(wire.Leader, wire.Lead)
		if seg.Kind == "" {
			seg.Kind = LeaderKind
		}
		segments = append(segments, seg)
	}
	if wire.Flower != nil {
		seg := *wire.Flower
		if seg.Kind == "" {
			seg.Kind = FlowerKind
		}
		if seg.Flowers == 0 {
			seg.Flowers = wire.Flowers
		}
		if seg.FlowerPicks == 0 {
			seg.FlowerPicks = wire.FlowerPicks
		}
		segments = append(segments, seg)
	} else if wire.Flowers > 0 {
		return fmt.Errorf("flowers requires a flower segment chart")
	}
	if wire.Marker != nil || wire.Finisher != nil || wire.Mark != nil {
		seg := derefSegment(wire.Marker, wire.Finisher, wire.Mark)
		if seg.Kind == "" {
			seg.Kind = MarkerKind
		}
		segments = append(segments, seg)
	}
	spec.Segments = segments
	return nil
}

func derefSegment(choices ...*Segment) Segment {
	for _, choice := range choices {
		if choice != nil {
			return *choice
		}
	}
	return Segment{}
}
