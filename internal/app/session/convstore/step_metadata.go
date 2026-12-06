package convstore

// step_metadata.go — the `steps.metadata` blob the clone writes.
//
// The clone used to write NULL for every step it produced: `metadata` was only
// ever copied through for a step loaded from an existing database. That made a
// clone-written trajectory unexplorable — no step carried a timestamp, so
// "how long did this turn spend in the model vs in the tools" could not be
// asked of the data the clone itself stores (measured 2026-12-03: every row a
// pigasus run wrote had metadata length 0, where a real agy row is ~820 B).
//
// The schema is the reference's: `gemini_coder.StepHeaderMetadata` with
// `createdAt` (field 1) and `completedAt` (field 2), each a
// `google.protobuf.Timestamp` whose fields are seconds (1) and nanos (2).
// Encoding only those two is deliberate — the rest of the reference's blob
// carries fields this clone does not model, and inventing them would be worse
// than leaving them out.

import "time"

// encodeStepMetadata renders a step's header metadata, or nil when it has
// nothing to say.
//
// nil (not an empty slice) is what the INSERT needs to keep an existing
// database's blob: the statement COALESCEs the incoming value, so an empty
// blob would overwrite a foreign row's metadata with nothing.
func encodeStepMetadata(s Step) []byte {
	if s.StartedAt.IsZero() && s.FinishedAt.IsZero() {
		return nil
	}
	var out []byte
	if !s.StartedAt.IsZero() {
		out = appendTimestampField(out, 1, s.StartedAt)
	}
	if !s.FinishedAt.IsZero() {
		out = appendTimestampField(out, 2, s.FinishedAt)
	}
	return out
}

// appendTimestampField appends one `field` whose value is an embedded
// Timestamp message.
func appendTimestampField(dst []byte, field int, t time.Time) []byte {
	var inner []byte
	inner = appendVarintField(inner, 1, uint64(t.Unix()))
	if n := t.Nanosecond(); n != 0 {
		inner = appendVarintField(inner, 2, uint64(n))
	}
	dst = appendVarint(dst, uint64(field)<<3|2) // wire type 2: length-delimited
	dst = appendVarint(dst, uint64(len(inner)))
	return append(dst, inner...)
}

func appendVarintField(dst []byte, field int, v uint64) []byte {
	dst = appendVarint(dst, uint64(field)<<3|0) // wire type 0: varint
	return appendVarint(dst, v)
}

func appendVarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}
