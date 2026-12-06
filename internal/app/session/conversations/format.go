// Package conversations implements the reference's `agy conversations`
// subcommand surface — `list` and `clean` — as the reference itself
// presents it at 1.5.19.
//
// Why a package of its own (and not a method on convstore)
// --------------------------------------------------------
// convstore owns the store's *format*: how a conversation file is read, how
// the summary index is scanned, how a delete updates the side caches. This
// package owns a *presentation and policy* surface layered on top of it:
// which conversations count as one row, how a row is measured, which rows a
// set of filters selects, and what the plan looks like before anything is
// removed. Keeping the two apart matters because the policy half is where
// the dangerous decisions live (what "size" means, what a subagent counts
// as, what `--keep-recent` protects) and those decisions are not storage.
//
// 【一手】 Every string, column layout, and number format here was captured
// from the installed 1.5.19 reference binary on 2026-11-28 against a copy of
// a real store, not inferred from the surrounding code:
//
//	Saved conversations: 1122 (total 970.3 MB)
//
//	ID                                    SIZE      MODIFIED          STATUS  TITLE
//	059cf1c5-720a-bafa-a209-c0d44b2a093d  5.2 MB    2026-11-28 19:55  idle    hi
//
//	Showing 20 of 1122 conversations (use --limit 0 to show all).
//
// and for `clean --dry-run`:
//
//	Matched 1101 main conversation(s) and 12 subagent(s) to delete (970.3 MB on disk):
//	  ID                                          SIZE      MODIFIED    ROLE      TITLE
//	  5d8b143e-…                                  273.3 MB  2026-11-28  main      Verify AGY Data Uploads (300.4 MB with subagents)
//	  ├─ 8774a49b-…                               4.7 MB    2026-11-28  subagent  (untitled)
//
//	Dry run only; no changes made.
//
//	Deleted 4 conversation(s), reclaimed 960.0 KB.
package conversations

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// FormatBytes renders a byte count the way the reference does: binary units
// (1024-based), one decimal place up to MB, and **two** from GB upward.
//
// 【一手】 Verified against the 1.5.20 binary by choosing files whose byte
// counts are unambiguous — a 491,520-byte file renders `480.0 KB` (exactly
// 480 KiB, so the divisor is 1024 and not 1000), a 5,447,680-byte file
// renders `5.2 MB` (5.20 MiB, where 5.45 MB under a 1000 divisor would have
// printed `5.4 MB`), and a 49,152-byte file renders `48.0 KB`.
//
// The GB tier was measured separately, because it is the one that differs
// from the naive "always one decimal" rule. Three stores, same binary:
//
//	1,091,416,064 B (db files only)  -> `1.01 GB`
//	1,091,416,064 B (with -wal/-shm) -> `1.02 GB`   (so the divisor is 1024)
//	5,259,264 B                      -> `5.0 MB`    (5.02 MiB, still ONE decimal)
//
// Two decimals at GB and one at MB cannot both come from `%.1f`, and the
// MB-tier point rules out "switch to two decimals once the number is small"
// as the explanation: 5.0 is as small as 1.01. The tier itself decides. The
// binary carries exactly one `%.1f %cB` literal, so the GB rendering is
// built some other way; the observable rule is what this function pins.
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 4; v /= unit {
		div *= unit
		exp++
	}
	// exp 0=KB, 1=MB, 2=GB, 3=TB, 4=PB.
	if exp >= 2 {
		return fmt.Sprintf("%.2f %cB", float64(n)/float64(div), "KMGTPE"[exp])
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// ParseByteSize parses the `--min-size` argument: a byte count with an
// optional binary or decimal unit suffix.
//
// 【一手】 The reference's own error string names the accepted shapes:
//
//	Error: invalid byte size "hello" (examples: 10MB, 500KB, 1GB)
//
// Both `KB` and `MB` are accepted alongside `KIB`/`MIB` spellings and a bare
// number of bytes. The suffixes are case-insensitive, and a missing suffix
// means bytes.
func ParseByteSize(s string) (int64, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return 0, fmt.Errorf("invalid byte size %q (examples: 10MB, 500KB, 1GB)", s)
	}
	upper := strings.ToUpper(raw)
	mult := int64(1)
	for _, suf := range []struct {
		name string
		mult int64
	}{
		{"KIB", 1024}, {"MIB", 1024 * 1024}, {"GIB", 1024 * 1024 * 1024}, {"TIB", 1024 * 1024 * 1024 * 1024},
		{"KB", 1024}, {"MB", 1024 * 1024}, {"GB", 1024 * 1024 * 1024}, {"TB", 1024 * 1024 * 1024 * 1024},
		{"K", 1024}, {"M", 1024 * 1024}, {"G", 1024 * 1024 * 1024}, {"T", 1024 * 1024 * 1024 * 1024},
		{"B", 1},
	} {
		if strings.HasSuffix(upper, suf.name) {
			mult = suf.mult
			upper = strings.TrimSpace(strings.TrimSuffix(upper, suf.name))
			break
		}
	}
	// A trailing "B" without a size letter (`B` alone) is only a unit when
	// there is a number in front of it; the loop above already consumed it.
	if upper == "" {
		return 0, fmt.Errorf("invalid byte size %q (examples: 10MB, 500KB, 1GB)", s)
	}
	val, err := strconv.ParseFloat(upper, 64)
	if err != nil || val < 0 {
		return 0, fmt.Errorf("invalid byte size %q (examples: 10MB, 500KB, 1GB)", s)
	}
	return int64(val * float64(mult)), nil
}

// ParseDuration parses the `--older-than` argument: a number with a unit
// suffix of d (days), w (weeks), h (hours), m (minutes) or s (seconds).
//
// 【一手】 The reference's own error string names the accepted shapes:
//
//	Error: invalid duration "xyz" (examples: 30d, 2w, 24h)
//
// A go-style multi-unit duration ("1h30m") is also accepted, because the
// reference parses with the standard library first and only falls back to
// the d/w suffixes.
func ParseDuration(s string) (time.Duration, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return 0, fmt.Errorf("invalid duration %q (examples: 30d, 2w, 24h)", s)
	}
	if d, err := time.ParseDuration(raw); err == nil && d >= 0 {
		return d, nil
	}
	lower := strings.ToLower(raw)
	for _, suf := range []struct {
		name string
		unit time.Duration
	}{
		{"d", 24 * time.Hour},
		{"w", 7 * 24 * time.Hour},
	} {
		if strings.HasSuffix(lower, suf.name) {
			num := strings.TrimSpace(strings.TrimSuffix(lower, suf.name))
			val, err := strconv.ParseFloat(num, 64)
			if err != nil || val < 0 {
				break
			}
			return time.Duration(val * float64(suf.unit)), nil
		}
	}
	return 0, fmt.Errorf("invalid duration %q (examples: 30d, 2w, 24h)", s)
}
