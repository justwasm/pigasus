package files

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"testing"
)

func TestLSMissingFileStatus(t *testing.T) {
	for _, method := range []string{"StatUri", "ReadFile", "ReadDir"} {
		t.Run(method, func(t *testing.T) {
			_, err, handled := LSRoute(LSSeams{FS: newLSScenarioFS()}, method, json.RawMessage(`{"uri":"file:///work/missing.txt"}`))
			if !handled || err == nil || err.Code != -32004 || err.GRPCStatus() != 5 {
				t.Fatalf("missing file must be NOT_FOUND, not INTERNAL: handled=%v err=%+v", handled, err)
			}
		})
	}
}

func TestLSReadErrorPreservesDeniedStatus(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{fmt.Errorf("wrapped: %w", fs.ErrNotExist), 5},
		{fmt.Errorf("wrapped: %w", fs.ErrPermission), 7},
		{fmt.Errorf("disk unavailable"), 13},
	} {
		if got := lsReadError(tc.err); got.GRPCStatus() != tc.status || got.Data != tc.err.Error() {
			t.Fatalf("file error status/detail changed: %+v", got)
		}
	}
}
