package transfer

import (
	"errors"
	"strings"
	"testing"
)

const acme = `{"schema":"3.0","name":"acme","sources":{"code":{"kind":"github","host":"api.example.invalid","credentialKey":"k"}},"organisations":{"acme":{"roles":{"code":"code"}}}}`

func document(version, org, host string) string {
	return `{"antlerTransfer":` + version + `,"organisations":[{"name":"` + org + `","repositories":["acme/app"]}],"profiles":[` + acme + `],` +
		`"credentials":[{"key":"k","host":"` + host + `","token":"pat.sample"}]}`
}

func TestParseReadsWhatAnotherDeviceNeeds(t *testing.T) {
	f, err := Parse([]byte(document("1", "acme", "https://api.example.invalid")))
	if err != nil {
		t.Fatal(err)
	}
	if c := f.Credentials[0].Stored(); c.Token != "pat.sample" || c.Host != "https://api.example.invalid" {
		t.Errorf("host %q", c.Host)
	}
	if len(f.Organisations) != 1 || f.Organisations[0].Repositories[0] != "acme/app" {
		t.Errorf("organisations %v", f.Organisations)
	}
}

func TestAPlainProfileIsNotATransferFile(t *testing.T) {
	if _, err := Parse([]byte(acme)); !errors.Is(err, ErrNotTransfer) {
		t.Errorf("err = %v", err)
	}
}

func TestParseRefusesWithoutQuotingTheToken(t *testing.T) {
	for name, doc := range map[string]string{
		"a newer version":           document("2", "acme", "https://api.example.invalid"),
		"an organisation not in it": document("1", "other", "https://api.example.invalid"),
		"a token for another host":  document("1", "acme", "https://elsewhere.invalid"),
		"a field of the wrong type": strings.Replace(document("1", "acme", "https://api.example.invalid"), `["acme/app"]`, `"pat.sample"`, 1),
	} {
		_, err := Parse([]byte(doc))
		if err == nil || errors.Is(err, ErrNotTransfer) || strings.Contains(err.Error(), "pat.sample") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
