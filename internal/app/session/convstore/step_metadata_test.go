package convstore

// step_metadata_test.go — a step this clone writes carries its timestamps.
//
// The clone wrote NULL metadata for every step it produced (measured
// 2026-12-03: every row a pigasus run wrote had metadata length 0, where a real
// agy row is ~820 B). Without a timestamp a stored trajectory cannot answer
// "how long did this take", which is the question the parallel-tool work
// exists to answer.

import (
	"testing"
	"time"
)

// TestEncodeStepMetadataRoundTrips writes the two timestamps and reads them
// back with an independent decoder, so the test does not prove the encoder
// against itself.
func TestEncodeStepMetadataRoundTrips(t *testing.T) {
	start := time.Date(2026, 12, 3, 2, 8, 34, 984_000_000, time.UTC)
	end := start.Add(669 * time.Millisecond)

	blob := encodeStepMetadata(Step{StartedAt: start, FinishedAt: end})
	if len(blob) == 0 {
		t.Fatal("no metadata produced for a timestamped step")
	}

	gotStart, gotEnd := decodeTestTimestamps(t, blob)
	if !gotStart.Equal(start) {
		t.Errorf("createdAt = %v, want %v", gotStart, start)
	}
	if !gotEnd.Equal(end) {
		t.Errorf("completedAt = %v, want %v", gotEnd, end)
	}
}

// TestEncodeStepMetadataIsNilWithoutTimestamps pins the COALESCE contract: a
// step with no timestamps must produce nil, not an empty blob, or the INSERT
// would overwrite a foreign row's metadata with nothing.
func TestEncodeStepMetadataIsNilWithoutTimestamps(t *testing.T) {
	if blob := encodeStepMetadata(Step{}); blob != nil {
		t.Errorf("a step with no timestamps produced %d bytes, want nil", len(blob))
	}
}

// decodeTestTimestamps walks the blob the way the reference's reader would.
func decodeTestTimestamps(t *testing.T, b []byte) (created, finished time.Time) {
	t.Helper()
	i := 0
	for i < len(b) {
		tag, n := readTestVarint(b[i:])
		if n == 0 {
			t.Fatal("truncated tag")
		}
		i += n
		field, wt := tag>>3, tag&7
		if wt != 2 {
			t.Fatalf("field %d has wire type %d, want 2", field, wt)
		}
		ln, m := readTestVarint(b[i:])
		if m == 0 {
			t.Fatal("truncated length")
		}
		i += m
		sub := b[i : i+int(ln)]
		i += int(ln)

		var secs, nanos int64
		j := 0
		for j < len(sub) {
			ft, fn := readTestVarint(sub[j:])
			if fn == 0 {
				break
			}
			j += fn
			v, vm := readTestVarint(sub[j:])
			j += vm
			switch ft >> 3 {
			case 1:
				secs = int64(v)
			case 2:
				nanos = int64(v)
			}
		}
		ts := time.Unix(secs, nanos)
		switch field {
		case 1:
			created = ts
		case 2:
			finished = ts
		default:
			t.Fatalf("unexpected field %d", field)
		}
	}
	return
}

func readTestVarint(b []byte) (uint64, int) {
	var v uint64
	var shift uint
	for i := 0; i < len(b); i++ {
		v |= uint64(b[i]&0x7F) << shift
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
		shift += 7
	}
	return 0, 0
}
