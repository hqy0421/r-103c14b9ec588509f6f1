package band_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"ribbonrelay/internal/band"
	"ribbonrelay/internal/draft"
	"ribbonrelay/internal/weave"
)

func sampleSpec() band.Spec {
	return band.Spec{
		Window:     draft.Window{Left: -1, Width: 5, FirstPick: 0},
		StartSide:  weave.Right,
		FloatLimit: 1,
		Warp:       []string{"indigo", "linen", "rust"},
		Segments: []band.Segment{
			{
				Name: "引线纹", Kind: band.LeaderKind, Picks: 3,
				Chart: draft.Chart{
					Warp: []string{"indigo", "linen", "rust"}, Weft: []string{"sand"},
					Rows: []string{"DDDD", "DDDD", "UUDD"},
				},
			},
			{
				Name: "主花", Kind: band.FlowerKind, Flowers: 2, FlowerPicks: 3,
				Chart: draft.Chart{
					Warp: []string{"indigo", "linen", "rust"}, Weft: []string{"sand", "moss"},
					Rows: []string{"UUDD", "UUDD", "DDUU"},
				},
			},
			{
				Name: "收尾标记", Kind: band.MarkerKind, Picks: 2,
				Chart: draft.Chart{
					Warp: []string{"indigo", "linen", "rust"}, Weft: []string{"scarlet"},
					Rows: []string{"UDUD", "DUDU"},
				},
			},
		},
	}
}

func TestCompileKeepsOneContinuousLoomAcrossSegments(t *testing.T) {
	spec := sampleSpec()
	plan, err := band.Compile(spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 11 {
		t.Fatalf("expected 11 continuous picks, got %d", len(plan.Steps))
	}
	wantWindow := draft.Window{Left: -1, Width: 5, FirstPick: 0, Picks: 11}
	if plan.Header.Window != wantWindow {
		t.Fatalf("wrong header window: %+v", plan.Header.Window)
	}
	wantWarp := []string{"rust", "indigo", "linen", "rust", "indigo"}
	if !reflect.DeepEqual(plan.Header.Warp, wantWarp) {
		t.Fatalf("wrong header warp colors: %v", plan.Header.Warp)
	}
	if len(plan.Segments) != 3 {
		t.Fatalf("expected three spans, got %+v", plan.Segments)
	}
	if plan.Segments[0] != (band.Span{Index: 0, Name: "引线纹", Kind: band.LeaderKind, FirstPick: 0, LastPick: 2, FirstOffset: 0, Picks: 3}) {
		t.Fatalf("wrong leader span: %+v", plan.Segments[0])
	}
	if plan.Segments[1] != (band.Span{Index: 1, Name: "主花", Kind: band.FlowerKind, FirstPick: 3, LastPick: 8, FirstOffset: 3, Picks: 6, Flowers: 2, FlowerPicks: 3}) {
		t.Fatalf("wrong flower span: %+v", plan.Segments[1])
	}
	if plan.Segments[2] != (band.Span{Index: 2, Name: "收尾标记", Kind: band.MarkerKind, FirstPick: 9, LastPick: 10, FirstOffset: 9, Picks: 2}) {
		t.Fatalf("wrong marker span: %+v", plan.Segments[2])
	}

	// Shuttle side alternates without resetting at segment boundaries.
	for i, step := range plan.Steps {
		wantFrom := spec.StartSide
		if i%2 == 1 {
			wantFrom = spec.StartSide.Opposite()
		}
		if step.From != wantFrom || step.To != wantFrom.Opposite() {
			t.Fatalf("pick %d has broken shuttle crossing: %s->%s (want %s->%s)",
				i, step.From, step.To, wantFrom, wantFrom.Opposite())
		}
		if step.Pick != i {
			t.Fatalf("step %d carries absolute pick %d", i, step.Pick)
		}
	}

	// Leader's last pick raises ends 0 and 1; the flower's first row needs the
	// same shed, so the boundary emits no moves while state is preserved.
	leaderLast := plan.Steps[2]
	if !reflect.DeepEqual(leaderLast.Raise, []int{0, 1}) || len(leaderLast.Lower) != 0 {
		t.Fatalf("wrong leader closing moves: raise %v lower %v", leaderLast.Raise, leaderLast.Lower)
	}
	flowerFirst := plan.Steps[3]
	if flowerFirst.Weft != "sand" || flowerFirst.From != weave.Left {
		t.Fatalf("first flower pick must open on fixed weft sand with carried side: %+v", flowerFirst)
	}
	if len(flowerFirst.Raise) != 0 || len(flowerFirst.Lower) != 0 {
		t.Fatalf("boundary must carry the shed without redundant moves: raise %v lower %v",
			flowerFirst.Raise, flowerFirst.Lower)
	}

	// The flower's second local row closes the first flower and opens the next
	// copy with the exact toggle diff against the carried shed.
	flowerThird := plan.Steps[5] // local k=2, row DDUU
	if !reflect.DeepEqual(flowerThird.Raise, []int{-1, 2, 3}) ||
		!reflect.DeepEqual(flowerThird.Lower, []int{0, 1}) || flowerThird.Weft != "sand" {
		t.Fatalf("wrong flower turning pick: %+v", flowerThird)
	}

	// Marker boundary toggles only the differences from the flower's final shed.
	markerFirst := plan.Steps[9]
	if markerFirst.Weft != "scarlet" ||
		!reflect.DeepEqual(markerFirst.Raise, []int{0}) ||
		!reflect.DeepEqual(markerFirst.Lower, []int{-1, 3}) {
		t.Fatalf("wrong marker boundary moves: %+v", markerFirst)
	}

	report, err := band.Inspect(spec, plan.Plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Differences) != 0 {
		t.Fatalf("compiled plan should proofread clean, got %+v", report.Differences)
	}
	if len(report.Rows) != 11 || len(report.Segments) != 3 {
		t.Fatalf("wrong report shape: rows=%d segments=%d", len(report.Rows), len(report.Segments))
	}
	for i, section := range report.Segments {
		if len(section.Differences) != 0 {
			t.Fatalf("segment %d has unexpected deviations: %+v", i, section.Differences)
		}
	}
}

func TestLeaderLengthDoesNotChangeFirstFlowerColors(t *testing.T) {
	flowerFaces := func(leaderPicks int) [][]draft.Cell {
		spec := sampleSpec()
		spec.Segments[0].Picks = leaderPicks
		plan, err := band.Compile(spec)
		if err != nil {
			t.Fatal(err)
		}
		report, err := band.Inspect(spec, plan.Plan)
		if err != nil {
			t.Fatal(err)
		}
		span := plan.Segments[1]
		faces := make([][]draft.Cell, 0, span.Picks)
		for _, row := range report.Rows[span.FirstOffset : span.FirstOffset+span.Picks] {
			faces = append(faces, slicesCloneCells(row.Cells))
		}
		first := plan.Steps[span.FirstOffset]
		if first.Weft != spec.Segments[1].Chart.Weft[0] {
			t.Fatalf("leader %d: first flower weft is %q, want %q", leaderPicks, first.Weft, spec.Segments[1].Chart.Weft[0])
		}
		opening := faces[0]
		for i, cell := range opening {
			end := spec.Window.Left + i
			if cell.Raised {
				if cell.Color != spec.Warp[draft.Wrap(end, len(spec.Warp))] {
					t.Fatalf("leader %d: raised opening cell at end %d has %q", leaderPicks, end, cell.Color)
				}
			} else if cell.Color != spec.Segments[1].Chart.Weft[0] {
				t.Fatalf("leader %d: first flower weft color at end %d is %q, want fixed %q",
					leaderPicks, end, cell.Color, spec.Segments[1].Chart.Weft[0])
			}
		}
		return faces
	}

	base := flowerFaces(3)
	for _, leaderPicks := range []int{1, 2, 4, 5, 7} {
		got := flowerFaces(leaderPicks)
		if !reflect.DeepEqual(got, base) {
			t.Fatalf("leader length %d changed the flower weave:\nbase=%+v\ngot =%+v", leaderPicks, base, got)
		}
	}
}

func slicesCloneCells(cells []draft.Cell) []draft.Cell {
	return append([]draft.Cell(nil), cells...)
}

func TestDeviationsNameSegmentAndLocalPick(t *testing.T) {
	spec := sampleSpec()

	// A bad weft at absolute pick 7 is flower-local pick 4: second flower,
	// second flower-pick (flower_picks=3 -> index 1, local 1).
	plan, err := band.Compile(spec)
	if err != nil {
		t.Fatal(err)
	}
	plan.Steps[7].Weft = "gold"
	report, err := band.Inspect(spec, plan.Plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Differences) != 3 {
		t.Fatalf("expected three exposed-weft deviations, got %+v", report.Differences)
	}
	for _, diff := range report.Differences {
		ref := diff.Segment
		if ref == nil {
			t.Fatalf("difference at pick %d lacks segment coordinates", diff.Pick)
		}
		if ref.Index != 1 || ref.Name != "主花" || ref.Kind != string(band.FlowerKind) ||
			ref.Pick != 4 || ref.FlowerIndex != 1 || ref.FlowerPick != 1 {
			t.Fatalf("wrong segment locator: %+v", ref)
		}
		if diff.Expected.Color != "sand" || diff.Actual.Color != "gold" {
			t.Fatalf("wrong color pair: %+v", diff)
		}
	}
	if len(report.Segments[1].Differences) != 3 ||
		len(report.Segments[0].Differences) != 0 || len(report.Segments[2].Differences) != 0 {
		t.Fatalf("deviations not grouped by segment: %+v", report.Segments)
	}

	// A deviation inside the leader is located as segment 0, local pick 0.
	leaderPlan, err := band.Compile(spec)
	if err != nil {
		t.Fatal(err)
	}
	leaderPlan.Steps[0].Weft = "gold"
	leaderReport, err := band.Inspect(spec, leaderPlan.Plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(leaderReport.Differences) != 5 {
		t.Fatalf("leader opening row should expose five weft cells, got %d", len(leaderReport.Differences))
	}
	for _, diff := range leaderReport.Differences {
		if diff.Segment == nil || diff.Segment.Index != 0 || diff.Segment.Pick != 0 ||
			diff.Segment.Kind != string(band.LeaderKind) {
			t.Fatalf("wrong leader locator: %+v", diff.Segment)
		}
	}
}

func TestInspectRejectsBrokenSegmentBoundaryCrossing(t *testing.T) {
	spec := sampleSpec()
	plan, err := band.Compile(spec)
	if err != nil {
		t.Fatal(err)
	}
	// Pick 3 is the flower first pick; the carried shuttle side is left.
	plan.Steps[3].From = weave.Right
	if _, err := band.Inspect(spec, plan.Plan); err == nil ||
		!strings.Contains(err.Error(), "must cross") {
		t.Fatalf("expected crossing error at segment boundary, got %v", err)
	}
}

func TestSpecValidation(t *testing.T) {
	valid := sampleSpec()
	cases := []struct {
		name string
		mut  func(*band.Spec)
		want string
	}{
		{"no segments", func(s *band.Spec) { s.Segments = nil }, "1 to 8"},
		{"bad float limit", func(s *band.Spec) { s.FloatLimit = 0 }, "float_limit"},
		{"bad start side", func(s *band.Spec) { s.StartSide = "top" }, "start_side"},
		{"bad width", func(s *band.Spec) { s.Window.Width = 0 }, "invalid warp width"},
		{"flower without length", func(s *band.Spec) {
			s.Segments[1].Flowers = 0
			s.Segments[1].FlowerPicks = 0
			s.Segments[1].Picks = 0
		}, "needs flowers"},
		{"too many total picks", func(s *band.Spec) { s.Segments[0].Picks = 512 }, "exceeds"},
		{"two leaders", func(s *band.Spec) {
			s.Segments = append([]band.Segment{s.Segments[0], s.Segments[0]}, s.Segments[1], s.Segments[2])
		}, "segment (leader)"},
		{"marker before leader", func(s *band.Spec) {
			s.Segments = []band.Segment{s.Segments[2], s.Segments[0]}
		}, "out of order"},
		{"unknown kind", func(s *band.Spec) { s.Segments[0].Kind = "dragon" }, "kind"},
		{"ragged rows", func(s *band.Spec) { s.Segments[0].Chart.Rows[0] = "DD" }, "U/D marks"},
		{"missing warp everywhere", func(s *band.Spec) {
			s.Warp = nil
			for i := range s.Segments {
				s.Segments[i].Chart.Warp = nil
			}
		}, "warp must have"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := band.Clone(valid)
			tc.mut(&spec)
			err := spec.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestShorthandJSONAcceptsNamedBlocksAndChineseKind(t *testing.T) {
	raw := `{
  "window": {"left": 0, "width": 2, "first_pick": 10},
  "start_side": "left",
  "float_limit": 2,
  "warp": ["a", "b"],
  "leader": {"kind": "引线纹", "chart": {"weft": ["w1"], "rows": ["DD"]}, "picks": 2},
  "flower": {"kind": "重复花段", "chart": {"weft": ["wf"], "rows": ["UD", "DU"]}},
  "flowers": 3,
  "flower_picks": 2,
  "marker": {"kind": "收尾标记", "chart": {"weft": ["wm"], "rows": ["UU"]}, "picks": 1}
}`
	var spec band.Spec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Segments) != 3 {
		t.Fatalf("expected three shorthand segments, got %+v", spec.Segments)
	}
	plan, err := band.Compile(spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 2+3*2+1 {
		t.Fatalf("wrong shorthand total: %d steps", len(plan.Steps))
	}
	if plan.Segments[0].Kind != band.LeaderKind || plan.Segments[1].Kind != band.FlowerKind ||
		plan.Segments[2].Kind != band.MarkerKind {
		t.Fatalf("Chinese kinds not normalized: %+v", plan.Segments)
	}
	if plan.Header.Window.FirstPick != 10 || plan.Steps[0].Pick != 10 {
		t.Fatalf("absolute axis not preserved: %+v", plan.Header.Window)
	}
	report, err := band.Inspect(spec, plan.Plan)
	if err != nil || len(report.Differences) != 0 {
		t.Fatalf("shorthand band should proofread clean: err=%v diffs=%+v", err, report.Differences)
	}
}
