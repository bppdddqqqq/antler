//go:build darwin || linux

package term

import (
	"io"
	"os"
	"strings"
	"testing"
)

// M12 (W5): the refusal is a sentence of its own. It carried the prompt it
// refused to show, so `antler auth add` without a terminal said
// "antler:   token (not echoed):  needs a terminal." -- the label's indent and
// colon in the middle of an error.
func TestTheNoTerminalRefusalCarriesNoPromptLabel(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	const prompt = "  token (not echoed): "
	_, err = ReadSecret(r, io.Discard, prompt)
	if err == nil {
		t.Fatal("a pipe was read as a terminal")
	}
	msg := err.Error()
	if strings.Contains(msg, "token (not echoed)") || strings.HasPrefix(msg, " ") {
		t.Errorf("the refusal carries the prompt: %q", msg)
	}
	if !strings.Contains(msg, "needs a terminal") {
		t.Errorf("the refusal does not say why: %q", msg)
	}
}
