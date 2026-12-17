package notify

import (
	"bytes"
	"testing"
)

func TestMentionsUser(t *testing.T) {
	cases := []struct {
		text string
		user string
		want bool
	}{
		{"hey @alice check this out", "alice", true},
		{"@Alice!", "alice", true},
		{"ping @here please", "alice", true},
		{"attention @channel", "alice", true},
		{"hello @all", "alice", true},
		{"email bob@alice.com", "alice", false},
		{"hey @alice_smith", "alice", false},
		{"hello world", "alice", false},
		{"", "alice", false},
		{"@alice", "", false},
	}
	for _, tc := range cases {
		if got := MentionsUser(tc.text, tc.user); got != tc.want {
			t.Errorf("MentionsUser(%q, %q) = %v, want %v", tc.text, tc.user, got, tc.want)
		}
	}
}

func TestAlertBell(t *testing.T) {
	var buf bytes.Buffer
	n := &Notifier{Bell: true, Desktop: false, Out: &buf}
	n.Alert("hytte", "hello")
	if buf.String() != "\a" {
		t.Fatalf("expected terminal bell, got %q", buf.String())
	}

	var silent bytes.Buffer
	(&Notifier{Bell: false, Desktop: false, Out: &silent}).Alert("hytte", "hello")
	if silent.Len() != 0 {
		t.Fatalf("expected no bell when disabled, got %q", silent.String())
	}
}
