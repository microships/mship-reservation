package core

import (
	"slices"
	"testing"
	"time"
)

var epoch = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

func hour(n int) time.Time   { return epoch.Add(time.Duration(n) * time.Hour) }
func slot(a, b int) Interval { return Interval{hour(a), hour(b)} }

var margins = STC{ProposalWindow: 24 * time.Hour, ConfirmationLead: 24 * time.Hour}

func calendar() Timeline {
	return Timeline{ID: "calendar", OwnerID: "owner", Offered: slot(0, 120)}
}
func row(i Interval, s State) Reservation {
	return Reservation{TimelineID: "calendar", Interval: i, State: s}
}

func TestSpacingAndContentionAgree(t *testing.T) {
	for _, tc := range []struct {
		name            string
		separation, gap time.Duration
		conflict        bool
	}{
		{"millisecond overlap", 0, -time.Millisecond, true},
		{"touching", 0, 0, false},
		{"separation", 15 * time.Minute, 0, true},
		{"just short", 15 * time.Minute, 15*time.Minute - time.Nanosecond, true},
		{"exactly enough", 15 * time.Minute, 15 * time.Minute, false},
		{"more than enough", time.Minute, time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tl := calendar()
			tl.Separation = tc.separation
			a, b := slot(1, 2), Interval{hour(2).Add(tc.gap), hour(4)}
			left, err := tl.Footprint(a)
			if err != nil {
				t.Fatal(err)
			}
			right, err := tl.Footprint(b)
			if err != nil {
				t.Fatal(err)
			}
			if left.Conflicts(right) != tc.conflict || right.Conflicts(left) != tc.conflict {
				t.Fatal("lock conflict")
			}
			if a.Overlaps(b) != (tc.gap < 0) {
				t.Fatal("physical overlap")
			}
			for _, pair := range [][2]Interval{{a, b}, {b, a}} {
				got := tl.Available(pair[0], []Reservation{row(pair[1], Confirmed)})
				if tc.conflict && got != ErrConflict || !tc.conflict && got != nil {
					t.Fatalf("admission: %v", got)
				}
			}
			right.TimelineID = "elsewhere"
			if left.Conflicts(right) {
				t.Fatal("different timeline blocked")
			}
		})
	}
}

func TestGaps(t *testing.T) {
	tl := calendar()
	tl.Offered = slot(9, 12)
	tl.Separation = 15 * time.Minute
	other := row(slot(9, 12), Confirmed)
	other.TimelineID = "other"
	rows := []Reservation{row(slot(10, 11), Confirmed), row(slot(9, 12), Proposed), other}
	want := []Interval{{hour(9), hour(10).Add(-15 * time.Minute)}, {hour(11).Add(15 * time.Minute), hour(12)}}
	for _, s := range []State{Canceled, Expired, Completed, Rejected, Invalidated} {
		if s.Family() != History {
			t.Fatal(s)
		}
		rows = append(rows, row(slot(9, 12), s))
	}
	got, err := tl.Gaps(rows)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	if got, err = tl.Gaps([]Reservation{row(slot(9, 12), Confirmed)}); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err = tl.Gaps(nil); err != nil || !slices.Equal(got, []Interval{tl.Offered}) {
		t.Fatal(got, err)
	}
	if _, err = tl.Gaps([]Reservation{row(slot(10, 11), "FUTURE")}); err != ErrInvalid {
		t.Fatal(err)
	}
}

func TestIntervalValidation(t *testing.T) {
	tl := calendar()
	if err := tl.Available(tl.Offered, nil); err != nil {
		t.Fatal(err)
	}
	for _, i := range []Interval{slot(-1, 1), slot(119, 121)} {
		if err := tl.Available(i, nil); err != ErrOutside {
			t.Fatal(err)
		}
	}
	for _, i := range []Interval{slot(2, 1), slot(3, 3)} {
		if err := tl.Available(i, nil); err != ErrInvalid {
			t.Fatal(err)
		}
	}
	tl.Separation = -1
	if err := tl.Validate(); err != ErrInvalid {
		t.Fatal(err)
	}
	for _, stc := range []STC{{ProposalWindow: -1}, {ConfirmationLead: -1}} {
		if err := stc.CheckProposal(hour(72), epoch); err != ErrInvalid {
			t.Fatal(err)
		}
	}
}

// Check the calendar and the predicate independently for every candidate
// within a small discrete horizon, with unsorted and overlapping exclusions.
func TestGapsMatchAdmission(t *testing.T) {
	tl := calendar()
	tl.Offered = slot(0, 12)
	rows := []Reservation{row(slot(9, 11), Confirmed), row(slot(0, 1), Confirmed), row(slot(6, 7), Confirmed)}
	for minutes := 0; minutes <= 120; minutes += 15 {
		tl.Separation = time.Duration(minutes) * time.Minute
		gaps, err := tl.Gaps(rows)
		if err != nil {
			t.Fatal(err)
		}
		for start := 0; start < 48; start++ {
			for end := start + 1; end <= 48; end++ {
				candidate := Interval{epoch.Add(time.Duration(start) * 15 * time.Minute), epoch.Add(time.Duration(end) * 15 * time.Minute)}
				fits := slices.ContainsFunc(gaps, func(gap Interval) bool { return gap.Contains(candidate) })
				if fits != (tl.Available(candidate, rows) == nil) {
					t.Fatalf("separation %d min, interval %v, gaps %v", minutes, candidate, gaps)
				}
			}
		}
	}
}
