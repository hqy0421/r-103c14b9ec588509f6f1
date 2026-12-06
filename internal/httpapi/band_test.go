package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"ribbonrelay/internal/band"
	"ribbonrelay/internal/httpapi"
	"ribbonrelay/internal/workroom"
)

func TestBandSegmentedOrderHTTP(t *testing.T) {
	server := httptest.NewServer(httpapi.New(workroom.New()))
	t.Cleanup(server.Close)
	var spec band.Spec
	readSample(t, "band-order.json", &spec)

	var plan band.Plan
	send(t, server, http.MethodPost, "/v1/band/compile", spec, http.StatusOK, &plan)
	if len(plan.Steps) != 11 || len(plan.Segments) != 3 {
		t.Fatalf("expected 11 steps across 3 segments, got %d steps / %d spans", len(plan.Steps), len(plan.Segments))
	}
	flower := plan.Segments[1]
	if flower.Kind != band.FlowerKind || flower.Flowers != 2 || flower.FlowerPicks != 3 || flower.Picks != 6 {
		t.Fatalf("wrong flower span: %+v", flower)
	}
	if plan.Steps[3].Weft != "sand" {
		t.Fatalf("first flower pick must keep the fixed opening weft, got %q", plan.Steps[3].Weft)
	}
	if plan.Steps[3].From != plan.Steps[2].To {
		t.Fatalf("shuttle side must carry into the flower segment: %s -> %s", plan.Steps[2].To, plan.Steps[3].From)
	}

	var report band.Report
	send(t, server, http.MethodPost, "/v1/band/inspect",
		map[string]any{"spec": spec, "observed": plan}, http.StatusOK, &report)
	if len(report.Differences) != 0 || len(report.Rows) != 11 {
		t.Fatalf("fresh band plan should proofread clean: %d differences", len(report.Differences))
	}

	// A tampered weft inside the second flower must be reported with the
	// segment index/name and the pick local to that segment.
	plan.Steps[7].Weft = "gold"
	send(t, server, http.MethodPost, "/v1/band/inspect",
		map[string]any{"spec": spec, "observed": plan}, http.StatusOK, &report)
	if len(report.Differences) != 3 {
		t.Fatalf("expected three deviations, got %+v", report.Differences)
	}
	for _, diff := range report.Differences {
		ref := diff.Segment
		if ref == nil || ref.Index != 1 || ref.Name != "主花" || ref.Pick != 4 ||
			ref.FlowerIndex != 1 || ref.FlowerPick != 1 {
			t.Fatalf("deviation not located to segment/local pick: %+v", diff.Segment)
		}
	}
	if len(report.Segments[1].Differences) != 3 {
		t.Fatalf("segment grouping wrong: %+v", report.Segments)
	}

	// The segmented order opens as an ordinary work order and advances in
	// batches through the same cursor/transcript contract.
	var status workroom.Status
	send(t, server, http.MethodPost, "/v1/band/orders", spec, http.StatusCreated, &status)
	if status.ID != "band-1" || status.Cursor != 0 || status.Position.Side != "right" {
		t.Fatalf("wrong opening band status: %+v", status)
	}
	path := "/v1/orders/" + status.ID

	var batch workroom.Batch
	send(t, server, http.MethodPost, path+"/advance",
		map[string]int{"cursor": 0, "count": 3}, http.StatusOK, &batch)
	if batch.Status.Cursor != 3 || len(batch.Steps) != 3 || len(batch.Proof.Rows) != 3 {
		t.Fatalf("wrong first band batch: %+v", batch.Status)
	}
	send(t, server, http.MethodPost, path+"/advance",
		map[string]int{"cursor": 0, "count": 1}, http.StatusConflict, nil)
	send(t, server, http.MethodPost, path+"/advance",
		map[string]int{"cursor": 3, "count": 9}, http.StatusUnprocessableEntity, nil)
	send(t, server, http.MethodPost, path+"/advance",
		map[string]int{"cursor": 3, "count": 8}, http.StatusOK, &batch)
	if !batch.Status.Complete || batch.Status.Cursor != 11 || len(batch.Steps) != 8 {
		t.Fatalf("wrong final band batch: %+v", batch.Status)
	}

	var transcript workroom.Transcript
	send(t, server, http.MethodGet, path+"/transcript?limit=64", nil, http.StatusOK, &transcript)
	if len(transcript.Steps) != 11 || !transcript.Status.Complete {
		t.Fatalf("wrong band transcript: %d steps complete=%v", len(transcript.Steps), transcript.Status.Complete)
	}

	// Invalid segment specifications are rejected with 422 like other drafts.
	bad := spec
	bad.FloatLimit = 0
	send(t, server, http.MethodPost, "/v1/band/compile", bad, http.StatusUnprocessableEntity, nil)
}
