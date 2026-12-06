package main

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Pressure struct {
	Avg10  float64 `json:"avg10"`
	Avg60  float64 `json:"avg60"`
	Avg300 float64 `json:"avg300"`
	Total  uint64  `json:"total_us"`
}
type Resource struct {
	Some  *Pressure `json:"some"`
	Full  *Pressure `json:"full"`
	Error string    `json:"error,omitempty"`
}
type Sample struct {
	Time      time.Time                      `json:"time"`
	Resources map[string]Resource            `json:"resources"`
	Groups    map[string]map[string]Resource `json:"groups,omitempty"`
	Counters  map[string]uint64              `json:"counters"`
	Rates     map[string]float64             `json:"rates"`
	Thermal   map[string]float64             `json:"thermal_c"`
	Errors    []string                       `json:"errors,omitempty"`
}

var resources = []string{"cpu", "memory", "io"}

func parsePressure(r io.Reader) (Resource, error) {
	var out Resource
	s := bufio.NewScanner(r)
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) == 0 {
			continue
		}
		if f[0] != "some" && f[0] != "full" {
			continue
		}
		p := Pressure{}
		seen := map[string]bool{}
		for _, field := range f[1:] {
			k, v, ok := strings.Cut(field, "=")
			if !ok {
				return out, fmt.Errorf("invalid PSI field")
			}
			if seen[k] {
				return out, fmt.Errorf("duplicate PSI field %s", k)
			}
			seen[k] = true
			if k == "total" {
				n, e := strconv.ParseUint(v, 10, 64)
				if e != nil {
					return out, e
				}
				p.Total = n
				continue
			}
			if k != "avg10" && k != "avg60" && k != "avg300" {
				continue
			}
			n, e := strconv.ParseFloat(v, 64)
			if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 100 {
				return out, fmt.Errorf("invalid PSI average")
			}
			switch k {
			case "avg10":
				p.Avg10 = n
			case "avg60":
				p.Avg60 = n
			case "avg300":
				p.Avg300 = n
			}
		}
		for _, k := range []string{"avg10", "avg60", "avg300", "total"} {
			if !seen[k] {
				return out, fmt.Errorf("missing %s", k)
			}
		}
		if f[0] == "some" {
			out.Some = &p
		} else {
			out.Full = &p
		}
	}
	if e := s.Err(); e != nil {
		return out, e
	}
	if out.Some == nil {
		return out, fmt.Errorf("missing some PSI")
	}
	return out, nil
}
func readPressure(path string) Resource {
	f, e := os.Open(path)
	if e != nil {
		return Resource{Error: e.Error()}
	}
	defer f.Close()
	p, e := parsePressure(f)
	if e != nil {
		return Resource{Error: e.Error()}
	}
	return p
}
func readCounters(path string, keys map[string]bool, dst map[string]uint64) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		v := strings.Fields(s.Text())
		if len(v) < 2 || !keys[v[0]] {
			continue
		}
		n, e := strconv.ParseUint(v[1], 10, 64)
		if e == nil {
			dst[v[0]] = n
		}
	}
	return s.Err()
}
func collect(groups []string, prev *Sample) Sample {
	s := Sample{Time: time.Now(), Resources: map[string]Resource{}, Groups: map[string]map[string]Resource{}, Counters: map[string]uint64{}, Rates: map[string]float64{}, Thermal: map[string]float64{}}
	for _, k := range resources {
		s.Resources[k] = readPressure("/proc/pressure/" + k)
	}
	for _, g := range groups {
		m := map[string]Resource{}
		for _, k := range resources {
			m[k] = readPressure(filepath.Join("/sys/fs/cgroup", g, k+".pressure"))
		}
		s.Groups[g] = m
	}
	for _, spec := range []struct {
		path string
		keys map[string]bool
	}{{"/proc/stat", map[string]bool{"ctxt": true, "processes": true}}, {"/proc/vmstat", map[string]bool{"pgfault": true, "pgmajfault": true, "pgscan_kswapd": true, "pgscan_direct": true, "pswpin": true, "pswpout": true}}} {
		if e := readCounters(spec.path, spec.keys, s.Counters); e != nil {
			s.Errors = append(s.Errors, e.Error())
		}
	}
	paths, _ := filepath.Glob("/sys/class/thermal/thermal_zone*/temp")
	for _, p := range paths {
		b, e := os.ReadFile(p)
		if e != nil {
			continue
		}
		n, e := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		if e == nil && n >= -100000 && n <= 250000 {
			s.Thermal[filepath.Base(filepath.Dir(p))] = n / 1000
		}
	}
	if prev != nil {
		dt := s.Time.Sub(prev.Time).Seconds()
		if dt > 0 {
			for k, v := range s.Counters {
				if old, ok := prev.Counters[k]; ok && v >= old {
					s.Rates[k] = float64(v-old) / dt
				}
			}
		}
	}
	return s
}
func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type Report struct {
	w     io.Writer
	color bool
}

func (r Report) paint(s, c string) string {
	if !r.color {
		return s
	}
	return "\033[" + c + "m" + s + "\033[0m"
}
func (r Report) section(s string) {
	fmt.Fprintf(r.w, "\n%s\n%s\n", r.paint(s, "1;36"), strings.Repeat("-", 76))
}
func (r Report) pressure(m map[string]Resource) {
	fmt.Fprintf(r.w, "%-8s %-6s %8s %8s %8s %14s  %s\n", "RESOURCE", "SCOPE", "10s %", "60s %", "300s %", "STALL (s)", "10s PRESSURE")
	for _, k := range resources {
		v := m[k]
		if v.Error != "" {
			fmt.Fprintf(r.w, "%-8s %s %q\n", k, r.paint("N/A", "33"), v.Error)
			continue
		}
		for _, row := range []struct {
			name string
			p    *Pressure
		}{{"some", v.Some}, {"full", v.Full}} {
			if row.p == nil {
				fmt.Fprintf(r.w, "%-8s %-6s %s\n", k, row.name, "N/A")
				continue
			}
			p := row.p
			n := int(math.Ceil(p.Avg10 / 10))
			c := "32"
			if p.Avg10 >= 10 {
				c = "33"
			}
			if p.Avg10 >= 50 {
				c = "31"
			}
			fmt.Fprintf(r.w, "%-8s %-6s %8.2f %8.2f %8.2f %14.3f  %s\n", k, row.name, p.Avg10, p.Avg60, p.Avg300, float64(p.Total)/1e6, r.paint(strings.Repeat("#", n)+strings.Repeat(".", 10-n), c))
		}
	}
}
func render(w io.Writer, s Sample, color bool) {
	r := Report{w, color}
	fmt.Fprintln(w, r.paint("AETHER 2.0  /  LINUX PRESSURE ANALYZER", "1;36"))
	fmt.Fprintln(w, s.Time.Format(time.RFC3339))
	r.section("SYSTEM PRESSURE")
	r.pressure(s.Resources)
	for _, g := range keys(s.Groups) {
		r.section("CGROUP " + strconv.Quote(g))
		r.pressure(s.Groups[g])
	}
	r.section("KERNEL COUNTERS")
	fmt.Fprintf(w, "%-24s %20s %18s\n", "COUNTER", "TOTAL", "DELTA / SEC")
	for _, k := range keys(s.Counters) {
		rate := "N/A"
		if v, ok := s.Rates[k]; ok {
			rate = fmt.Sprintf("%.2f", v)
		}
		fmt.Fprintf(w, "%-24s %20d %18s\n", k, s.Counters[k], rate)
	}
	r.section("THERMAL ZONES")
	if len(s.Thermal) == 0 {
		fmt.Fprintln(w, "No readable thermal zones")
	}
	for _, k := range keys(s.Thermal) {
		fmt.Fprintf(w, "%-24s %8.1f C\n", k, s.Thermal[k])
	}
	if len(s.Errors) > 0 {
		r.section("COLLECTION ERRORS")
		for _, e := range s.Errors {
			fmt.Fprintf(w, "%q\n", e)
		}
	}
	fmt.Fprintln(w, "\nPSI measures stall time, not utilization. Colors are illustrative thresholds.")
}
func export(path string, history []Sample) error {
	if path == "" {
		return nil
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".aether-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		e = enc.Encode(history)
	case ".csv":
		c := csv.NewWriter(f)
		e = c.Write([]string{"time", "group", "resource", "scope", "avg10", "avg60", "avg300", "total_us", "error"})
		for _, s := range history {
			groups := map[string]map[string]Resource{"": s.Resources}
			for g, m := range s.Groups {
				groups[g] = m
			}
			for _, g := range keys(groups) {
				for _, k := range resources {
					r := groups[g][k]
					for _, v := range []struct {
						name string
						p    *Pressure
					}{{"some", r.Some}, {"full", r.Full}} {
						if e != nil {
							break
						}
						row := []string{s.Time.Format(time.RFC3339Nano), g, k, v.name, "", "", "", "", r.Error}
						if v.p != nil {
							row[4] = fmt.Sprint(v.p.Avg10)
							row[5] = fmt.Sprint(v.p.Avg60)
							row[6] = fmt.Sprint(v.p.Avg300)
							row[7] = fmt.Sprint(v.p.Total)
						}
						e = c.Write(row)
					}
				}
			}
		}
		c.Flush()
		if e == nil {
			e = c.Error()
		}
	default:
		return fmt.Errorf("export extension must be json or csv")
	}
	if e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func run() error {
	interval := flag.Duration("interval", 2*time.Second, "sampling interval")
	watch := flag.Bool("watch", false, "repeat sampling until interrupted")
	count := flag.Int("count", 0, "number of samples in watch mode; zero means unlimited")
	limit := flag.Int("history", 120, "maximum retained samples")
	groups := flag.String("groups", "", "comma-separated relative cgroup paths")
	output := flag.String("export", "", "export history on exit (.json/.csv)")
	plain := flag.Bool("plain", false, "disable ANSI colors")
	eco := flag.Bool("eco", false, "sample at least every five seconds")
	format := flag.String("format", "table", "table or jsonl")
	flag.Parse()
	if *eco && *interval < 5*time.Second {
		*interval = 5 * time.Second
	}
	if *interval < time.Second || *limit < 1 || *limit > 3600 || *count < 0 || (*format != "table" && *format != "jsonl") || flag.NArg() != 0 {
		return fmt.Errorf("invalid options")
	}
	if *output != "" && strings.ToLower(filepath.Ext(*output)) != ".json" && strings.ToLower(filepath.Ext(*output)) != ".csv" {
		return fmt.Errorf("invalid export extension")
	}
	var gs []string
	seen := map[string]bool{}
	for _, g := range strings.Split(*groups, ",") {
		if g == "" {
			continue
		}
		g = filepath.Clean(g)
		if filepath.IsAbs(g) || g == ".." || strings.HasPrefix(g, "../") {
			return fmt.Errorf("invalid cgroup path")
		}
		if !seen[g] {
			gs = append(gs, g)
			seen[g] = true
		}
		if len(gs) > 16 {
			return fmt.Errorf("too many groups")
		}
	}
	info, _ := os.Stdout.Stat()
	color := !*plain && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && info != nil && info.Mode()&os.ModeCharDevice != 0
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	var prev *Sample
	history := make([]Sample, 0, *limit)
	enc := json.NewEncoder(os.Stdout)
loop:
	for n := 1; ; n++ {
		s := collect(gs, prev)
		prev = &s
		if len(history) == *limit {
			copy(history, history[1:])
			history = history[:len(history)-1]
		}
		history = append(history, s)
		if *format == "jsonl" {
			if e := enc.Encode(s); e != nil {
				return e
			}
		} else {
			render(os.Stdout, s, color)
		}
		if (!*watch && *count == 0) || (*count > 0 && n >= *count) {
			break
		}
		timer := time.NewTimer(*interval)
		select {
		case <-stop:
			timer.Stop()
			break loop
		case <-timer.C:
		}
	}
	return export(*output, history)
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
