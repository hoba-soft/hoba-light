package agent

import (
	"errors"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"testing"
)

func TestBackupKeyDiscovery(t *testing.T) {
	p, e := objectcrypto.NewProfile("correct")
	must(t, e)
	for _, tc := range []struct {
		name             string
		encrypted        bool
		supplied, answer string
		promptErr        error
		calls            int
		wantErr          bool
	}{
		{name: "plain"},
		{name: "automatic", encrypted: true, answer: "correct", calls: 1},
		{name: "supplied", encrypted: true, supplied: "correct"},
		{name: "unrelated supplied", encrypted: true, supplied: "wrong", answer: "correct", calls: 1},
		{name: "wrong entered", encrypted: true, answer: "wrong", calls: 3, wantErr: true},
		{name: "skip", encrypted: true, calls: 1, wantErr: true},
		{name: "no terminal", encrypted: true, promptErr: errors.New("no terminal"), calls: 1, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var profile *objectcrypto.Profile
			if tc.encrypted {
				profile = &p
			}
			ring, e := objectcrypto.New([]string{tc.supplied}, nil, profile)
			must(t, e)
			calls := 0
			ring.SetPrompt(func(objectcrypto.Profile, int) (string, error) { calls++; return tc.answer, tc.promptErr })
			e = ring.CheckWrite()
			if (e != nil) != tc.wantErr || calls != tc.calls {
				t.Fatalf("calls=%d error=%v", calls, e)
			}
		})
	}
}
