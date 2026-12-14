package display

import (
	"bytes"
	"testing"
	"time"
)

func TestProgressPrinterVerify(t *testing.T) {
	var out bytes.Buffer
	now := time.Unix(1, 0)
	print := ProgressPrinter(&out, func() time.Time { return now }, nil)
	print(Progress{Operation: "Verify", Done: 1, Total: -1, Current: "a\nb", Errors: 1})
	print(Progress{Operation: "Verify", Done: 2, Total: -1, Current: "throttled"})
	print(Progress{Operation: "Verify", Done: 3, Total: 3, Errors: 2})
	const want = "Verify: 1 objects checked, 1 issues [00:00:00]  a b\nVerify: 3/3 (100%)  2 errors [00:00:00]\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}
