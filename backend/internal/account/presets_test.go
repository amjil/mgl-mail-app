package account

import "testing"

func TestPresetsAndIMAPID(t *testing.T) {
	p, ok := FindPreset("163")
	if !ok || !p.RequireIMAPID || !p.AutoSavesSent {
		t.Fatalf("unexpected 163 preset: %+v", p)
	}
	if !RequiresIMAPID("custom", "imap.yeah.net") {
		t.Fatal("expected imap.yeah.net to require IMAP ID")
	}
	if RequiresIMAPID("gmail", "imap.gmail.com") {
		t.Fatal("gmail should not force IMAP ID")
	}
}
