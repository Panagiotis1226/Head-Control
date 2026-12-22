package dnsrecords

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/panagiotis1226/head-control/internal/store"
)

func manager(t *testing.T, name, content string) (*Manager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(path, st), path
}

var sample = []Record{
	{Name: "v6.example.internal", Type: "AAAA", Value: "fd7a:115c:a1e0::3"},
	{Name: "grafana.example.internal", Type: "A", Value: "100.64.0.3"},
}

// The file is read and written in the format its extension names, the way
// headscale 0.30 reads it. Each form written here was checked with
// `headscale check extra-records`.
func TestFormatsFollowTheExtension(t *testing.T) {
	for _, tc := range []struct {
		name, existing, wantPrefix string
	}{
		{"records.json", "", "[\n  {\n    \"name\": \"grafana.example.internal\","},
		{"records.hujson", "[\n  // by hand\n  {\"name\": \"old.example.internal\", \"value\": \"100.64.0.9\"},\n]\n", "[\n  {\n    \"name\":"},
		{"records.yaml", "- name: old.example.internal\n  value: 100.64.0.9\n", "- name: grafana.example.internal\n  type: A\n  value: 100.64.0.3\n"},
		{"records.yml", "", "- name: grafana.example.internal\n"},
	} {
		m, path := manager(t, tc.name, tc.existing)
		before, err := m.Load()
		if err != nil {
			t.Fatalf("%s: load: %v", tc.name, err)
		}
		if tc.existing != "" {
			// A record written by hand without a type gets the one its
			// address implies.
			if len(before.Records) != 1 || before.Records[0].Type != "A" || before.Records[0].Name != "old.example.internal" {
				t.Fatalf("%s: loaded %+v", tc.name, before.Records)
			}
		}
		after, err := m.Save(sample, before.Hash)
		if err != nil {
			t.Fatalf("%s: save: %v", tc.name, err)
		}
		onDisk, _ := os.ReadFile(path)
		if !strings.HasPrefix(string(onDisk), tc.wantPrefix) {
			t.Errorf("%s: file starts %q, want %q", tc.name, onDisk, tc.wantPrefix)
		}
		// Sorted by name, and what was written reads back the same.
		again, err := m.Load()
		if err != nil || len(again.Records) != 2 || again.Records[0].Name != "grafana.example.internal" || again.Hash != after.Hash {
			t.Errorf("%s: read back %+v, %v", tc.name, again, err)
		}
	}
}

func TestEmptyAndClearedFiles(t *testing.T) {
	for _, name := range []string{"r.json", "r.yaml"} {
		m, path := manager(t, name, "")
		st, err := m.Load()
		if err != nil || len(st.Records) != 0 {
			t.Fatalf("%s: a missing file is no records: %+v, %v", name, st, err)
		}
		if _, err := m.Save([]Record{}, ""); err != nil {
			t.Fatalf("%s: saving no records: %v", name, err)
		}
		onDisk, _ := os.ReadFile(path)
		if string(onDisk) != "[]\n" {
			t.Errorf("%s: an empty list is written as [], got %q", name, onDisk)
		}
	}
}

// Headscale 0.30 does not read a file without a known extension, and stops
// at start-up on a file it cannot read: such a file is never written.
func TestUnknownExtensionIsNotWritten(t *testing.T) {
	m, path := manager(t, "extra-records", "")
	if _, err := m.Save(sample, ""); err == nil || !strings.Contains(err.Error(), ".json") {
		t.Fatalf("want an error naming the extensions, got %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("nothing may be written")
	}
	if KnownExtension("/etc/headscale/extra.JSON") != true || KnownExtension("/etc/headscale/extra.txt") {
		t.Error("KnownExtension")
	}
}

func TestInvalidRecordsAreRefused(t *testing.T) {
	m, path := manager(t, "r.json", "[]\n")
	for _, bad := range [][]Record{
		{{Name: "x.example.internal", Type: "TXT", Value: "hello"}},
		{{Name: "x.example.internal", Type: "A", Value: "fd7a::1"}},
		{{Name: "x.example.internal", Type: "AAAA", Value: "100.64.0.1"}},
		{{Name: "bad name", Type: "A", Value: "100.64.0.1"}},
		{{Name: "x.example.internal", Type: "A", Value: "100.64.0.1"}, {Name: "x.example.internal", Type: "A", Value: "100.64.0.2"}},
	} {
		if _, err := m.Save(bad, ""); err == nil {
			t.Errorf("%+v should be refused", bad)
		}
	}
	if onDisk, _ := os.ReadFile(path); string(onDisk) != "[]\n" {
		t.Errorf("a refused save must not touch the file: %q", onDisk)
	}
}

func TestBrokenFileIsReported(t *testing.T) {
	for name, content := range map[string]string{"r.json": "[{\"name\": ", "r.yaml": "- name: [unclosed\n"} {
		m, _ := manager(t, name, content)
		if _, err := m.Load(); err == nil {
			t.Errorf("%s: a broken file should be an error", name)
		}
	}
}
