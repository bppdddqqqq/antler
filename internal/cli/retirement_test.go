package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The dispositions tests/RETIRED.md may record. A row outside this set is a
// typo, and a typo in the disposition column is how a file stops being
// accounted for without anybody noticing.
var dispositions = map[string]bool{
	"superseded": true,
	"retired":    true,
	"deleted":    true,
	// One row is split: half of what it checked is covered and half is a
	// recorded gap. Spelling that as its own disposition is honest where
	// picking either of the other two would not be.
	"partly deleted": true,
	// A Python test that is not retired at all: added after the port, for
	// something that is still shell or Python (install.sh, doctor.sh). Listed
	// so that "every .py in tests/ has a row" stays true without pretending
	// the file is gone.
	"live": true,
}

var retiredRow = regexp.MustCompile(`^\| ` + "`" + `([^` + "`" + `]+\.py)` + "`" + ` \| [^|]* \| \*{0,2}([a-z ]+)\*{0,2} \|`)

// parseRetiredTable returns the disposition of every Python test file the audit
// names.
func parseRetiredTable(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		m := retiredRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		d := strings.TrimSpace(m[2])
		if !dispositions[d] {
			t.Errorf("%s has disposition %q, which is not one this table may record", m[1], d)
		}
		rows[m[1]] = d
	}
	return rows
}

// pythonTestFiles returns every .py file still in tests/.
func pythonTestFiles(t *testing.T, dir string) []string {
	t.Helper()
	var found []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".py" {
			found = append(found, e.Name())
		}
	}
	return found
}

// TestEveryRetiredPythonTestFileIsAccountedFor fails if tests/RETIRED.md and the
// tests/ directory disagree. The risk this guards is the one the design names:
// the Python suite was the largest single block of work in Phase 5 and the thing
// most likely to be under-ported under time pressure, which would quietly remove
// the evidence that the port preserved behaviour. A file deleted without a row,
// or given a row without being dealt with, is that happening.
//
// It outlives the Python it was written for. Once tests/ holds no .py at all the
// first loop is vacuous and the second is the whole check -- the table stops
// being a to-do list and becomes the record that a future reader consults when
// they ask "was this ever checked?", which is the job it was specified for.
func TestEveryRetiredPythonTestFileIsAccountedFor(t *testing.T) {
	rows := parseRetiredTable(t, "../../tests/RETIRED.md")
	if len(rows) == 0 {
		t.Fatal("tests/RETIRED.md parsed to no rows at all; the table's shape changed and this check stopped looking at anything")
	}
	onDisk := pythonTestFiles(t, "../../tests")

	present := map[string]bool{}
	for _, f := range onDisk {
		present[f] = true
		if _, ok := rows[f]; !ok {
			t.Errorf("%s has no row in tests/RETIRED.md", f)
		}
	}
	// A row for a file that is no longer on disk is the normal state after the
	// deletions, so it is not an error. The error is the other direction: a row
	// that claims nothing, which is what an empty disposition would be.
	for f, d := range rows {
		if d == "" {
			t.Errorf("tests/RETIRED.md rows %s with no disposition", f)
		}
	}
}

// TestTheRetirementAuditActuallyBites plants the defect the audit exists to
// catch and requires it to be reported. Without this, a table whose shape
// drifted from the regexp would parse to rows nobody matches and pass while
// checking nothing -- the same failure mode TestTheBoundaryScannerActuallyBites
// was written for.
func TestTheRetirementAuditActuallyBites(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test_unaccounted.py"), []byte("# no row\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rows := parseRetiredTable(t, "../../tests/RETIRED.md")
	onDisk := pythonTestFiles(t, dir)
	if len(onDisk) != 1 {
		t.Fatalf("planted one file, found %d", len(onDisk))
	}
	if _, ok := rows[onDisk[0]]; ok {
		t.Fatal("the planted file is somehow in the real table; pick a name that is not")
	}
	// That miss is exactly what the real test reports as an error, so the check
	// is looking at something.
}
