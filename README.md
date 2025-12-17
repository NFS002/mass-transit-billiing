## Mass transit billing (Go)

### Build and run

```bash
go run main.go zone_map.csv journey_data.csv output.csv
```

To build a binary:

```bash
go build -o mass_transit_billing main.go
./transit_billing zone_map.csv journey_data.csv output.csv
```

### Tests


```bash
go test ./...
```

### Parallel processing flag

- Parallel processing can be toggled via the `useParallelProcessing` flag in `main.go` (defaults to sequential/off). 

You can benchmark the difference with:

```bash
go test -run ^$ -bench BenchmarkCalculateBillsParallelVsSequential ./...
```

Previous results show signficant performance gains using parallel processing over large data sets but little to no difference for small data sets:

For example, processing billing for 1000 users (10000000 journeys) gives 2683559509 ns/op for sequential and 275646717 ns/op for parallel:

```
BenchmarkCalculateBillsParallelVsSequential/sequential-8         	       1	2683559509 ns/op
2025/11/29 00:14:13 processing billing for 1000 users (10000000 journeys)
2025/11/29 00:14:13 using parallel processing
BenchmarkCalculateBillsParallelVsSequential/parallel-8           	       1	1275646717 ns/op
```

### Debug logging

- Verbose logging is controlled by the `debug` boolean near the top of `main.go` (defaults to `false`). Set it to `true` before building/running to print information on key processing events.


### Sample data

Example invocations using the sample CSVs in `test-data/`:

```bash
go run main.go test-data/zone-maps/simple-zone-map.csv test-data/journeys/simple-journeys.csv output.csv
go run main.go test-data/zone-maps/minimal-zone-map.csv test-data/journeys/missing-journey.csv output.csv
```

### Assumptions

- Input CSVs only use the schemas shown in the provided example
- Journey timestamps match a `YYYY-MM-DDTHH:MM:SS` format
- A multiday journey (with an IN and OUT on different days) are charges as two seperate unmatched journeys, i.e there is a 2 * £5 charge
- Charges are calculated as pennies/cents using integer values and then are displayed as floating point numbers to decimal places
