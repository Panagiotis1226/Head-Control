// Package dnsrecords manages the file behind headscale's
// dns.extra_records_path. Headscale watches that file and hot-reloads on
// change (checksum-based), so writes use stable, sorted serialization and
// atomic same-directory renames; no restart or signal is needed. Only A and
// AAAA records are supported — they are the only types Tailscale clients
// process.
//
// Headscale 0.30 picks the format from the file's extension: .yaml and .yml
// are YAML, .json and .hujson are JSON that may carry comments and trailing
// commas. It also refuses to start with a file that is not valid, so what is
// written here is checked first and always in the form headscale documents:
// a list of {name, type, value}.
package dnsrecords

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/tailscale/hujson"
	"go.yaml.in/yaml/v4"

	"github.com/panagiotis1226/head-control/internal/store"
)

// Record is one extra DNS record ({name, type, value}).
type Record struct {
	Name  string `json:"name" yaml:"name"`
	Type  string `json:"type" yaml:"type"`
	Value string `json:"value" yaml:"value"`
}

// Extensions headscale 0.30 accepts for the extra-records file.
var knownExtensions = map[string]bool{".json": true, ".hujson": true, ".yaml": true, ".yml": true}

// KnownExtension reports whether headscale 0.30 can read a file of this
// name: it takes the format from the extension and refuses any other.
func KnownExtension(path string) bool {
	return knownExtensions[strings.ToLower(filepath.Ext(path))]
}

func isYAML(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".yaml" || ext == ".yml"
}

// parse reads records in the format the file's extension names. A record
// without a type gets the one its address implies, as headscale does.
func parse(path string, buf []byte) ([]Record, error) {
	records := []Record{}
	if len(strings.TrimSpace(string(buf))) == 0 {
		return records, nil
	}
	if isYAML(path) {
		if err := yaml.Unmarshal(buf, &records); err != nil {
			return nil, fmt.Errorf("extra-records file is not a YAML list of {name, type, value}: %w", err)
		}
	} else {
		std, err := hujson.Standardize(buf)
		if err != nil {
			return nil, fmt.Errorf("extra-records file is not valid JSON: %w", err)
		}
		if err := json.Unmarshal(std, &records); err != nil {
			return nil, fmt.Errorf("extra-records file is not a JSON array of {name, type, value}: %w", err)
		}
	}
	if records == nil {
		records = []Record{}
	}
	for i := range records {
		if records[i].Type != "" {
			continue
		}
		if ip := net.ParseIP(records[i].Value); ip != nil {
			if ip.To4() != nil {
				records[i].Type = "A"
			} else {
				records[i].Type = "AAAA"
			}
		}
	}
	return records, nil
}

// format writes records in the format the file's extension names.
func format(path string, records []Record) ([]byte, error) {
	if isYAML(path) {
		if len(records) == 0 {
			return []byte("[]\n"), nil
		}
		return yaml.Marshal(records)
	}
	buf, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(buf, '\n'), nil
}

// Manager edits one extra-records file.
type Manager struct {
	path string
	st   *store.Store
	mu   sync.Mutex
}

// New builds a Manager for the file at path ("" disables the feature).
func New(path string, st *store.Store) *Manager {
	return &Manager{path: path, st: st}
}

// Enabled reports whether an extra-records path is configured.
func (m *Manager) Enabled() bool { return m.path != "" }

// Writable reports whether the file can be written.
func (m *Manager) Writable() bool {
	if m.path == "" {
		return false
	}
	f, err := os.OpenFile(m.path, os.O_WRONLY, 0)
	if err != nil {
		if os.IsNotExist(err) {
			// Creating the file counts as writable if the directory allows it.
			probe, err := os.CreateTemp(filepath.Dir(m.path), ".probe-*")
			if err != nil {
				return false
			}
			probe.Close()
			os.Remove(probe.Name())
			return true
		}
		return false
	}
	f.Close()
	return true
}

// State is what the DNS page renders.
type State struct {
	Records []Record `json:"records"`
	Hash    string   `json:"hash"` // conflict-detection token for saves
}

// Load reads the current records. A missing file is an empty list.
func (m *Manager) Load() (*State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadLocked()
}

func (m *Manager) loadLocked() (*State, error) {
	buf, err := os.ReadFile(m.path)
	if os.IsNotExist(err) {
		return &State{Records: []Record{}, Hash: store.HashContent("")}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading extra-records file: %w", err)
	}
	records, err := parse(m.path, buf)
	if err != nil {
		return nil, err
	}
	return &State{Records: records, Hash: store.HashContent(string(buf))}, nil
}

// ConflictError signals the file changed since the client loaded it.
type ConflictError struct{ Current *State }

func (e *ConflictError) Error() string {
	return "the extra-records file changed since you loaded it"
}

var hostnameLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

// Validate checks one record.
func Validate(r Record) error {
	switch r.Type {
	case "A":
		ip := net.ParseIP(r.Value)
		if ip == nil || ip.To4() == nil {
			return fmt.Errorf("record %q: value %q is not a valid IPv4 address", r.Name, r.Value)
		}
	case "AAAA":
		ip := net.ParseIP(r.Value)
		if ip == nil || ip.To4() != nil {
			return fmt.Errorf("record %q: value %q is not a valid IPv6 address", r.Name, r.Value)
		}
	default:
		return fmt.Errorf("record %q: type must be A or AAAA (Tailscale clients only process those), got %q", r.Name, r.Type)
	}
	name := strings.TrimSuffix(r.Name, ".")
	if name == "" || len(name) > 253 {
		return fmt.Errorf("record name %q is not a valid DNS name", r.Name)
	}
	for _, label := range strings.Split(name, ".") {
		if !hostnameLabel.MatchString(label) {
			return fmt.Errorf("record name %q has an invalid label %q", r.Name, label)
		}
	}
	return nil
}

// Save validates and writes the full record set. expectedHash must match the
// file's current hash (from Load) or a ConflictError is returned; pass "" to
// force-overwrite.
func (m *Manager) Save(records []Record, expectedHash string) (*State, error) {
	for _, r := range records {
		if err := Validate(r); err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	for _, r := range records {
		k := r.Name + "/" + r.Type
		if seen[k] {
			return nil, fmt.Errorf("duplicate record %s (%s)", r.Name, r.Type)
		}
		seen[k] = true
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	current, err := m.loadLocked()
	if err != nil {
		return nil, err
	}
	if expectedHash != "" && current.Hash != expectedHash {
		return nil, &ConflictError{Current: current}
	}

	// Headscale 0.30 takes the format from the extension and stops at
	// start-up on a file it cannot read, so nothing is written to a file it
	// would refuse.
	if !KnownExtension(m.path) {
		return nil, fmt.Errorf("the extra-records file %s must end in .json, .hujson, .yaml or .yml for headscale 0.30 to read it; rename it, and update dns.extra_records_path and EXTRA_RECORDS_PATH", filepath.Base(m.path))
	}

	// Stable output: sorted records and fields in a fixed order, so the same
	// records always give the same file.
	// Never nil: an empty list must be written as [], not as null.
	sorted := append([]Record{}, records...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Name != sorted[j].Name {
			return sorted[i].Name < sorted[j].Name
		}
		return sorted[i].Type < sorted[j].Type
	})
	buf, err := format(m.path, sorted)
	if err != nil {
		return nil, err
	}

	dir := filepath.Dir(m.path)
	tmp, err := os.CreateTemp(dir, ".extra-records-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("creating temp file (is the mount writable?): %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(buf); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Chmod(tmpName, 0o644); err == nil {
		// best-effort; headscale only needs read access
	}
	if err := os.Rename(tmpName, m.path); err != nil {
		return nil, fmt.Errorf("replacing extra-records file: %w", err)
	}
	if m.st != nil {
		m.st.SaveExtraRecordsVersion(string(buf))
	}
	return &State{Records: sorted, Hash: store.HashContent(string(buf))}, nil
}
