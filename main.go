package main

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	baseFare             = 200   // in cents
	invalidFare          = 500   // in cents
	dailyCap             = 1500  // in cents
	monthlyCap           = 10000 // in cents
	timeLayout           = "2006-01-02T15:04:05"
	defaultZoneSurcharge = 10 // in cents
)

const (
	directionIn  = "IN"
	directionOut = "OUT"
)

// Flag to process journeys by user and calculate totals in parallel (using go-routines).
// Parallel processing is off by default.
var useParallelProcessing = false

// Enable verbose logging when true.
var debug bool = false

type fareKind string

const (
	fareJourney      fareKind = "journey"
	fareMissingEntry fareKind = "missing_entry"
	fareMissingExit  fareKind = "missing_exit"
	fareMultiday     fareKind = "multiday_journey"
)

type fare struct {
	Kind   fareKind
	Amount int
	Time   time.Time
}

type journey struct {
	UserID    string
	Station   string
	Direction string
	Time      time.Time
}

type userState struct {
	UserId        string
	Pending       *journey       // Unmatched 'IN' journey
	DailyTotals   map[string]int // key: YYYY-MM-DD, in cents
	MonthlyTotals map[string]int // key: YYYY-MM, in cents
	Fares         []fare         // breakdown of applied fares
	Total         int            // Total charges in cents
}

func Debugf(format string, args ...any) {
	if debug {
		log.Printf(format, args...)
	}
}

func main() {
	if len(os.Args) != 4 {
		log.Fatalf("Usage: %s <zones_file_path> <journey_data_path> <output_file_path>\n", filepath.Base(os.Args[0]))
	}

	zonePath := os.Args[1]
	journeyPath := os.Args[2]
	outputPath := os.Args[3]

	zoneCharges, err := loadZoneMap(zonePath)
	if err != nil {
		panic(fmt.Errorf("error loading zone map: %w", err))
	}
	Debugf("loaded %d zones", len(zoneCharges))

	journeys, err := loadJourneys(journeyPath)
	if err != nil {
		panic(fmt.Errorf("error loading journeys: %w", err))
	}
	Debugf("loaded %d journeys", len(journeys))

	users, err := calculateBills(zoneCharges, journeys)
	if err != nil {
		panic(fmt.Errorf("error calculating bills: %v", err))
	}

	if err := writeBills(outputPath, users); err != nil {
		panic(fmt.Errorf("error writing output: %w", err))
	}
}

func loadZoneMap(path string) (map[string]int, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	reader := csv.NewReader(file)
	reader.FieldsPerRecord = 2
	header, err := reader.Read()
	if err != nil {
		return nil, err
	}

	expectedHeader := []string{"station", "zone"}
	if !reflect.DeepEqual(expectedHeader, header) {
		return nil, fmt.Errorf("zone map header must be: %s", strings.Join(expectedHeader, ","))
	}

	zoneCharges := make(map[string]int)
	records, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}

	for _, record := range records {
		station := strings.ToLower(strings.TrimSpace(record[0]))
		zoneNumber, err := strconv.Atoi(strings.TrimSpace(record[1]))

		if err != nil {
			return nil, fmt.Errorf("invalid zone value for station %q: %q", station, record[1])
		}

		charge, err := zoneSurchargeForNumber(zoneNumber)
		if err != nil {
			return nil, fmt.Errorf("invalid zone charge for zone (%s, %d): %v", station, zoneNumber, err)
		}

		zoneCharges[station] = charge
	}

	return zoneCharges, nil
}

func loadJourneys(path string) ([]journey, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	reader := csv.NewReader(file)
	reader.FieldsPerRecord = 4
	header, err := reader.Read()
	if err != nil {
		return nil, err
	}
	expectedHeader := []string{"user_id", "station", "direction", "time"}
	if !reflect.DeepEqual(expectedHeader, header) {
		return nil, fmt.Errorf("journey header must be %s", strings.Join(expectedHeader, ","))
	}

	records, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}

	var journeys []journey
	for idx, record := range records {
		userId := strings.TrimSpace(record[0])
		station := strings.ToLower(strings.TrimSpace(record[1]))
		direction := strings.ToUpper(strings.TrimSpace(record[2]))
		time, err := time.Parse(timeLayout, strings.TrimSpace(record[3]))

		if err != nil {
			return nil, fmt.Errorf("invalid time for station %s at index %d: %q", station, idx, record[3])
		}

		journeys = append(journeys, journey{
			UserID:    userId,
			Station:   station,
			Direction: direction,
			Time:      time,
		})
	}

	return journeys, nil
}

// calculateBills processes journeys and returns per-user state (totals and fare breakdowns).
func calculateBills(zoneCharges map[string]int, journeys []journey) ([]*userState, error) {
	var (
		userStates map[string]*userState
		err        error
	)

	userJourneys := groupJourneysByUser(journeys)
	Debugf("processing billing for %d users (%d journeys)", len(userJourneys), len(journeys))

	if useParallelProcessing {
		Debugf("using parallel processing")
		userStates, err = processJourneysByUserParallel(userJourneys, zoneCharges)
	} else {
		Debugf("using sequential processing")
		userStates, err = processJourneysByUserSequential(userJourneys, zoneCharges)
	}
	if err != nil {
		return nil, err
	}
	if useParallelProcessing {
		return aggregateMonthlyTotalsParallel(userStates), nil
	}
	return aggregateMonthlyTotalsSequential(userStates), nil
}

func handleIn(state *userState, j journey) {
	if state.Pending != nil {
		Debugf("Invalid state charge: Umatched journey: %v", state.Pending)
		applyCharge(state, invalidFare, state.Pending.Time, fareMissingExit)
	}
	state.Pending = &j
}

func handleOut(state *userState, j journey, zoneCharges map[string]int) error {
	if state.Pending == nil {
		Debugf("Invalid state charge: No IN journey for %v", j)
		applyCharge(state, invalidFare, j.Time, fareMissingEntry)
		return nil
	}

	// Journeys must end the same day; otherwise treat both as separate missing journeys.
	if !sameDay(state.Pending.Time, j.Time) {
		Debugf("Invalid state charges: Multiday journey (%v, %v)", state.Pending, j)
		// Apply an invalid fare charge for both legs of the journey
		applyCharge(state, invalidFare, state.Pending.Time, fareMultiday)
		applyCharge(state, invalidFare, j.Time, fareMultiday)
		state.Pending = nil
		return nil
	}

	entryCharge, ok := zoneCharges[state.Pending.Station]
	if !ok {
		return fmt.Errorf("unknown station: %q", state.Pending.Station)
	}
	exitCharge, ok := zoneCharges[j.Station]
	if !ok {
		return fmt.Errorf("unknown station: %q", j.Station)
	}

	cost := baseFare + entryCharge + exitCharge
	applyCharge(state, cost, j.Time, fareJourney)
	state.Pending = nil
	return nil
}

func applyCharge(state *userState, amount int, at time.Time, kind fareKind) {
	dayKey := at.Format("2006-01-02")
	monthKey := at.Format("2006-01")

	chargesPerDay := state.DailyTotals[dayKey]
	chargesPerMonth := state.MonthlyTotals[monthKey]

	remainingDailyCharges := dailyCap - chargesPerDay
	remainingMonthlyCharges := monthlyCap - chargesPerMonth

	if remainingDailyCharges < 0 {
		remainingDailyCharges = 0
	}
	if remainingMonthlyCharges < 0 {
		remainingMonthlyCharges = 0
	}

	adjustedAmount := minInt(amount, remainingDailyCharges, remainingMonthlyCharges)

	if adjustedAmount <= 0 {
		return
	}

	state.DailyTotals[dayKey] = chargesPerDay + adjustedAmount
	state.MonthlyTotals[monthKey] = chargesPerMonth + adjustedAmount
	state.Fares = append(state.Fares, fare{Kind: kind, Amount: adjustedAmount, Time: at})
	state.Total += adjustedAmount
}

var zoneSurcharges = map[int]int{
	1: 80,
	2: 50,
	3: 50,
	4: 30,
	5: 30,
}

func zoneSurchargeForNumber(zone int) (int, error) {
	if zone < 1 {
		return 0, fmt.Errorf("zone numbers must be >= 1, got %d", zone)
	}
	if val, ok := zoneSurcharges[zone]; ok {
		return val, nil
	}
	return defaultZoneSurcharge, nil
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func minInt(values ...int) int {
	if len(values) == 0 {
		return 0
	}
	m := values[0]
	for _, v := range values[1:] {
		if v < m {
			m = v
		}
	}
	return m
}

// processUserJourneys applies all journeys for a single user and returns the resulting state.
func processUserJourneys(userId string, journeys []journey, zoneCharges map[string]int) (*userState, error) {
	state := &userState{
		UserId:        userId,
		DailyTotals:   make(map[string]int),
		MonthlyTotals: make(map[string]int),
	}

	for _, ev := range journeys {
		switch ev.Direction {
		case directionIn:
			handleIn(state, ev)
		case directionOut:
			if err := handleOut(state, ev, zoneCharges); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unknown direction %q", ev.Direction)
		}
	}

	if state.Pending != nil {
		applyCharge(state, invalidFare, state.Pending.Time, fareMissingExit)
		state.Pending = nil
	}

	return state, nil
}

func processJourneysByUserSequential(userJourneys map[string][]journey, zoneCharges map[string]int) (map[string]*userState, error) {
	userStates := make(map[string]*userState, len(userJourneys))
	for userId, j := range userJourneys {
		state, err := processUserJourneys(userId, j, zoneCharges)
		if err != nil {
			return nil, err
		}
		userStates[userId] = state
	}
	return userStates, nil
}

func processJourneysByUserParallel(userJourneys map[string][]journey, zoneCharges map[string]int) (map[string]*userState, error) {
	type job struct {
		userId   string
		journeys []journey
	}
	type result struct {
		userId string
		state  *userState
		err    error
	}

	workerCount := runtime.NumCPU()
	if workerCount < 1 {
		workerCount = 1
	}

	jobs := make(chan job, len(userJourneys))
	results := make(chan result, len(userJourneys))

	var wg sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				state, err := processUserJourneys(j.userId, j.journeys, zoneCharges)
				results <- result{userId: j.userId, state: state, err: err}
			}
		}()
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	for userId, js := range userJourneys {
		jobs <- job{userId: userId, journeys: js}
	}
	close(jobs)

	userStates := make(map[string]*userState, len(userJourneys))
	var firstErr error
	for res := range results {
		if res.err != nil && firstErr == nil {
			firstErr = res.err
		} else if res.state == nil && firstErr == nil {
			firstErr = fmt.Errorf("state is nil for user %s", res.userId)
		}

		if res.state != nil {
			userStates[res.userId] = res.state
		}
	}

	if firstErr != nil {
		return nil, firstErr
	}

	return userStates, nil
}

func groupJourneysByUser(journeys []journey) map[string][]journey {
	userJourneys := make(map[string][]journey)
	for _, ev := range journeys {
		userJourneys[ev.UserID] = append(userJourneys[ev.UserID], ev)
	}
	return userJourneys
}

func aggregateMonthlyTotalsSequential(users map[string]*userState) []*userState {
	out := make([]*userState, 0, len(users))
	for _, state := range users {
		vals := slices.Collect(maps.Values(state.MonthlyTotals))
		total := sumInt(vals)
		state.Total = total
		out = append(out, state)
	}
	slices.SortFunc(out, func(a, b *userState) int {
		return strings.Compare(a.UserId, b.UserId)
	})
	return out
}

func aggregateMonthlyTotalsParallel(users map[string]*userState) []*userState {
	type job struct {
		userId string
		state  *userState
	}
	type result struct {
		userId string
		total  int
		state  *userState
	}

	workerCount := runtime.NumCPU()
	if workerCount < 1 {
		workerCount = 1
	}

	jobs := make(chan job, len(users))
	results := make(chan result, len(users))

	var wg sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				vals := slices.Collect(maps.Values(j.state.MonthlyTotals))
				total := sumInt(vals)
				j.state.Total = total
				results <- result{userId: j.userId, total: total, state: j.state}
			}
		}()
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	for userId, state := range users {
		jobs <- job{userId: userId, state: state}
	}
	close(jobs)

	resultsSlice := make([]*userState, 0, len(users))
	for r := range results {
		if r.state != nil {
			r.state.Total = r.total
			resultsSlice = append(resultsSlice, r.state)
		}
	}

	slices.SortFunc(resultsSlice, func(a, b *userState) int {
		return strings.Compare(a.UserId, b.UserId)
	})

	return resultsSlice
}

func sumInt(vals []int) int {
	total := 0
	for _, v := range vals {
		total += v
	}
	return total
}

func formatCents(amount int) string {
	return fmt.Sprintf("%.2f", float64(amount)/100)
}

func writeBills(path string, users []*userState) error {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	defer out.Close()

	writer := csv.NewWriter(out)
	writer.Comma = ','
	defer writer.Flush()

	slices.SortFunc(users, func(a, b *userState) int {
		return cmp.Compare(a.UserId, b.UserId)
	})

	for _, user := range users {
		if err := writer.Write([]string{
			user.UserId,
			formatCents(user.Total),
		}); err != nil {
			return err
		}
	}

	return writer.Error()
}
