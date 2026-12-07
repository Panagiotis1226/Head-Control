package store

import (
	"fmt"
	"testing"
	"time"
)

func TestPrunePolicyVersionsKeepsNewest(t *testing.T) {
	st := newSessionStore(t)
	for i := 1; i <= 12; i++ {
		if _, err := st.SavePolicyVersion(PolicyVersion{Source: "ui", Content: fmt.Sprintf("v%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := st.PrunePolicyVersions(5)
	if err != nil || removed != 7 {
		t.Fatalf("removed %d (err %v), want 7", removed, err)
	}
	versions, _ := st.ListPolicyVersions(100)
	if len(versions) != 5 {
		t.Fatalf("%d versions left, want 5", len(versions))
	}
	newest, _ := st.GetPolicyVersion(versions[0].ID)
	oldest, _ := st.GetPolicyVersion(versions[4].ID)
	if newest.Content != "v12" || oldest.Content != "v8" {
		t.Fatalf("kept %s..%s, want v8..v12", oldest.Content, newest.Content)
	}
	// The newest hash still drives external-change detection.
	if h, _ := st.LatestPolicyHash(); h != HashContent("v12") {
		t.Fatal("latest hash changed by pruning")
	}
	if removed, _ := st.PrunePolicyVersions(5); removed != 0 {
		t.Fatalf("second prune removed %d, want 0", removed)
	}
}

func TestPruneExtraRecordsVersions(t *testing.T) {
	st := newSessionStore(t)
	for i := 0; i < 6; i++ {
		if err := st.SaveExtraRecordsVersion(fmt.Sprintf("[%d]", i)); err != nil {
			t.Fatal(err)
		}
	}
	if removed, err := st.PruneExtraRecordsVersions(2); err != nil || removed != 4 {
		t.Fatalf("removed %d (err %v), want 4", removed, err)
	}
}

func TestPruneHandoffsByAge(t *testing.T) {
	st := newSessionStore(t)
	st.AppendHandoff(Handoff{AuthID: "old", Kind: "register", Status: "ok", Time: time.Now().Add(-100 * 24 * time.Hour)})
	st.AppendHandoff(Handoff{AuthID: "recent", Kind: "register", Status: "ok", Time: time.Now().Add(-10 * 24 * time.Hour)})
	if removed, err := st.PruneHandoffs(90 * 24 * time.Hour); err != nil || removed != 1 {
		t.Fatalf("removed %d (err %v), want 1", removed, err)
	}
	left, _ := st.ListHandoffs(10)
	if len(left) != 1 || left[0].AuthID != "recent" {
		t.Fatalf("left %+v, want only the recent entry", left)
	}
}
