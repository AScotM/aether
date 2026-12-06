# Aether 2.0 — Linux Pressure Analyzer

Read-only Linux PSI, cgroup v2, scheduler, VM counters and thermal diagnostics. No animation, external dependencies or graphics. GPLv3. Target Go 1.27; tested with Go 1.23.2.

## Build

```sh
go build -o aether main.go
go test -race -v main.go main_test.go
```

## Usage

```sh
./aether
./aether -watch -interval 2s
./aether -count 10 -interval 2s -export report.json
./aether -watch -groups system.slice,user.slice -eco
./aether -count 3 -format jsonl -export pressure.csv
./aether -plain
```

Default is one sample. Watch prints one report per sample, without screen clearing. Eco enforces at least five seconds between samples. History retains up to 120 samples by default (1–3600 configurable). JSON contains all telemetry; CSV contains system and selected cgroup PSI only. Exports replace the destination atomically on normal exit or handled SIGINT/SIGTERM. No PNG or frame controls. Color is disabled for redirected output, NO_COLOR (nonempty), TERM=dumb or -plain.

PSI averages are percentages of stall time, not CPU utilization. Some means at least one task stalled; full means all non-idle tasks stalled. System CPU full is not meaningful on Linux. Bars use illustrative 10% and 50% color thresholds, not health verdicts. Rates require two samples and suppress counter decreases. Missing pressure data is N/A, not zero. Thermal zones depend on kernel exposure and may be absent in VMs. Cgroup paths are relative to /sys/fs/cgroup; at most 16. No automatic discovery. No diskstats collection. The test environment lacks PSI files, so real PSI values were tested with fixtures, not live Fedora telemetry.
