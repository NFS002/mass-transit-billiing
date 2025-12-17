package main

import (
	"fmt"
	"testing"
	"time"
)

var testZoneMap = map[string]int{
	"think_tank_terminus": 1,
	"payments_junction":   2,
	"core_cross":          3,
	"cloud_lane":          2,
}

func parseTime(t *testing.T, val string) time.Time {
	t.Helper()
	parsed, err := time.Parse(timeLayout, val)
	if err != nil {
		t.Fatalf("parse time %q: %v", val, err)
	}
	return parsed
}

func loadTestZoneMap(t testing.TB, raw map[string]int) map[string]int {
	t.Helper()
	zoneCharges := make(map[string]int, len(raw))
	for station, zoneNumber := range raw {
		charge, err := zoneSurchargeForNumber(zoneNumber)
		if err != nil {
			t.Fatalf("invalid zone number for station %s: %v", station, err)
		}
		zoneCharges[station] = charge
	}
	return zoneCharges
}

func findUserState(t *testing.T, states []*userState, userId string) *userState {
	t.Helper()
	for _, s := range states {
		if s == nil {
			t.Fatalf("empty user state")
		}
		if s.UserId == userId {
			return s
		}
	}
	t.Fatalf("user %q not found", userId)
	return nil
}

func TestCalculateBillsExampleData(t *testing.T) {

	journeys := []journey{
		{UserID: "user1", Station: "think_tank_terminus", Direction: "IN", Time: parseTime(t, "2022-04-04T09:40:00")},
		{UserID: "user2", Station: "think_tank_terminus", Direction: "IN", Time: parseTime(t, "2022-04-04T09:50:00")},
		{UserID: "user1", Station: "core_cross", Direction: "OUT", Time: parseTime(t, "2022-04-04T13:55:00")},
		{UserID: "user3", Station: "think_tank_terminus", Direction: "IN", Time: parseTime(t, "2022-04-05T11:30:00")},
		{UserID: "user3", Station: "cloud_lane", Direction: "OUT", Time: parseTime(t, "2022-04-05T12:02:11")},
		{UserID: "user3", Station: "cloud_lane", Direction: "IN", Time: parseTime(t, "2022-04-05T13:44:07")},
		{UserID: "user3", Station: "core_cross", Direction: "OUT", Time: parseTime(t, "2022-04-05T14:30:37")},
		{UserID: "user3", Station: "think_tank_terminus", Direction: "IN", Time: parseTime(t, "2022-04-05T15:14:12")},
		{UserID: "user3", Station: "payments_junction", Direction: "OUT", Time: parseTime(t, "2022-04-05T15:24:28")},
		{UserID: "user3", Station: "payments_junction", Direction: "IN", Time: parseTime(t, "2022-04-05T20:14:52")},
		{UserID: "user3", Station: "think_tank_terminus", Direction: "OUT", Time: parseTime(t, "2022-04-05T21:42:00")},
		{UserID: "user3", Station: "think_tank_terminus", Direction: "IN", Time: parseTime(t, "2022-04-05T22:10:00")},
		{UserID: "user3", Station: "payments_junction", Direction: "OUT", Time: parseTime(t, "2022-04-05T23:40:00")},
		{UserID: "user3", Station: "payments_junction", Direction: "IN", Time: parseTime(t, "2022-04-06T05:10:00")},
		{UserID: "user3", Station: "think_tank_terminus", Direction: "OUT", Time: parseTime(t, "2022-04-06T07:40:00")},
	}

	zoneCharges := loadTestZoneMap(t, testZoneMap)

	states, err := calculateBills(zoneCharges, journeys)
	if err != nil {
		t.Fatalf("calculate bills: %v", err)
	}

	expected := map[string]int{
		"user1": 330,
		"user2": 500,
		"user3": 1830,
	}

	for user, expected := range expected {
		state := findUserState(t, states, user)
		if state.Total != expected {
			t.Fatalf("user %s: expected %s, but got %s", user, formatCents(expected), formatCents(state.Total))
		}
	}
}

func TestDailyAndMonthlyCaps(t *testing.T) {
	zoneCharges := loadTestZoneMap(t, map[string]int{"z1": 1})
	var journeys []journey

	// Seven days, each with five journeys at £3.60, should hit daily cap (£15) and then monthly cap (£100).
	for day := 0; day < 7; day++ {
		for i := 0; i < 5; i++ {
			inTime := parseTime(t, "2022-04-01T08:00:00").AddDate(0, 0, day).Add(time.Duration(i) * time.Hour)
			outTime := inTime.Add(15 * time.Minute)
			journeys = append(journeys, journey{UserID: "user", Station: "z1", Direction: "IN", Time: inTime})
			journeys = append(journeys, journey{UserID: "user", Station: "z1", Direction: "OUT", Time: outTime})
		}
	}

	states, err := calculateBills(zoneCharges, journeys)
	if err != nil {
		t.Fatalf("calculate bills: %v", err)
	}

	result := findUserState(t, states, "user")
	if result.Total != monthlyCap {
		t.Fatalf("user: expected monthly cap of %d, but got %d", monthlyCap, result.Total)
	}
}

func TestMissingJourneys(t *testing.T) {
	zoneCharges := loadTestZoneMap(t, map[string]int{"a": 1, "b": 2})
	journeys := []journey{
		{UserID: "u1", Station: "a", Direction: "IN", Time: parseTime(t, "2022-01-01T08:00:00")},
		{UserID: "u1", Station: "a", Direction: "IN", Time: parseTime(t, "2022-01-01T10:00:00")}, // triggers missing OUT for first
		{UserID: "u1", Station: "b", Direction: "OUT", Time: parseTime(t, "2022-01-01T10:30:00")},
		{UserID: "u2", Station: "a", Direction: "OUT", Time: parseTime(t, "2022-01-01T09:00:00")}, // OUT without IN
	}

	states, err := calculateBills(zoneCharges, journeys)
	if err != nil {
		t.Fatalf("calculate bills: %v", err)
	}

	u1 := findUserState(t, states, "u1")
	u2 := findUserState(t, states, "u2")

	if u1.Total != 830 { // 5.00 penalty + 3.30 valid journey
		t.Fatalf("u1: expected 830, got %d", u1.Total)
	}
	if u2.Total != 500 {
		t.Fatalf("u2: expected 500 got %d", u2.Total)
	}

	if len(u1.Fares) == 0 || len(u2.Fares) == 0 {
		t.Fatalf("u1: missing invalid fare flags")
	}

	hasMissingEntry := false
	hasMissingExit := false
	for _, f := range u2.Fares {
		if f.Kind == fareMissingEntry {
			hasMissingEntry = true
		}
	}
	for _, f := range u1.Fares {
		if f.Kind == fareMissingExit {
			hasMissingExit = true
		}
	}
	if !hasMissingEntry {
		t.Fatalf("u2: expected missing entry fare")
	}
	if !hasMissingExit {
		t.Fatalf("u1: expected missing exit fare")
	}
}

func TestEmptyJourneys(t *testing.T) {
	zoneCharges := loadTestZoneMap(t, map[string]int{"a": 1})
	var journeys []journey
	states, err := calculateBills(zoneCharges, journeys)
	if err != nil {
		t.Fatalf("calculate bills: %v", err)
	}
	if len(states) != 0 {
		t.Fatalf("expected no user states, got %d", len(states))
	}
}

func TestUnknownDirection(t *testing.T) {
	zoneCharges := loadTestZoneMap(t, map[string]int{"a": 1})
	journeys := []journey{
		{UserID: "u1", Station: "a", Direction: "SIDEWAYS", Time: parseTime(t, "2022-01-01T08:00:00")},
	}
	if _, err := calculateBills(zoneCharges, journeys); err == nil {
		t.Fatalf("expected error for unknown direction")
	}
}

func TestUnknownStation(t *testing.T) {
	zoneCharges := loadTestZoneMap(t, map[string]int{"a": 1})
	journeys := []journey{
		{UserID: "u1", Station: "a", Direction: "IN", Time: parseTime(t, "2022-01-01T08:00:00")},
		{UserID: "u1", Station: "b", Direction: "OUT", Time: parseTime(t, "2022-01-01T09:00:00")}, // unknown station
	}
	if _, err := calculateBills(zoneCharges, journeys); err == nil {
		t.Fatalf("expected error for unknown station")
	}
}

func TestMultidayJourneyChargesAsInvalid(t *testing.T) {
	zoneCharges := loadTestZoneMap(t, map[string]int{"a": 1})
	journeys := []journey{
		{UserID: "u1", Station: "a", Direction: "IN", Time: parseTime(t, "2022-01-01T23:50:00")},
		{UserID: "u1", Station: "a", Direction: "OUT", Time: parseTime(t, "2022-01-02T00:10:00")}, // different day
	}
	states, err := calculateBills(zoneCharges, journeys)
	if err != nil {
		t.Fatalf("calculate bills: %v", err)
	}
	u1 := findUserState(t, states, "u1")
	if u1.Total != invalidFare*2 { // both legs charged invalid fare
		t.Fatalf("u1: expected charges for two invalid fares (%d), but got %d", invalidFare*2, u1.Total)
	}
	hasMultiday := false
	for _, f := range u1.Fares {
		if f.Kind == fareMultiday {
			hasMultiday = true
		}
	}
	if !hasMultiday {
		t.Fatalf("u1: expected multiday fare")
	}
}

func BenchmarkCalculateBillsParallelVsSequential(b *testing.B) {
	orig := useParallelProcessing
	defer func() { useParallelProcessing = orig }()

	zoneCharges := loadTestZoneMap(b, map[string]int{"a": 1, "b": 2})
	journeys := makeBenchmarkJourneys(1000, 5000) // 1000 users * 5000 journeys each

	b.Run("sequential", func(b *testing.B) {
		useParallelProcessing = false
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := calculateBills(zoneCharges, journeys); err != nil {
				b.Fatalf("calculate bills sequential: %v", err)
			}
		}
	})

	b.Run("parallel", func(b *testing.B) {
		useParallelProcessing = true
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := calculateBills(zoneCharges, journeys); err != nil {
				b.Fatalf("calculate bills parallel: %v", err)
			}
		}
	})

}

func makeBenchmarkJourneys(userCount, journeysPerUser int) []journey {
	journeys := make([]journey, 0, userCount*journeysPerUser)
	baseTime := time.Date(2022, 1, 1, 8, 0, 0, 0, time.UTC)

	for u := 0; u < userCount; u++ {
		userID := fmt.Sprintf("user-%d", u)
		for j := 0; j < journeysPerUser; j++ {
			inTime := baseTime.Add(time.Duration(j*30) * time.Minute)
			outTime := inTime.Add(15 * time.Minute)
			journeys = append(journeys, journey{UserID: userID, Station: "a", Direction: directionIn, Time: inTime})
			journeys = append(journeys, journey{UserID: userID, Station: "b", Direction: directionOut, Time: outTime})
		}
	}
	return journeys
}
