package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestPressure(t *testing.T) {
	r, e := parsePressure(strings.NewReader("some avg10=1.25 avg60=2 avg300=3 total=123\nfull avg10=0 avg60=0 avg300=0 total=0\n"))
	if e != nil || r.Some == nil || r.Some.Total != 123 || r.Full == nil {
		t.Fatal(r, e)
	}
}
func TestMalformed(t *testing.T) {
	for _, s := range []string{"", "some avg10=NaN avg60=0 avg300=0 total=1", "some avg10=0 total=1"} {
		if _, e := parsePressure(strings.NewReader(s)); e == nil {
			t.Fatal(s)
		}
	}
}
func TestRender(t *testing.T) {
	var b bytes.Buffer
	render(&b, Sample{}, false)
	if !strings.Contains(b.String(), "N/A") || strings.Contains(b.String(), "\x1b") {
		t.Fatal(b.String())
	}
}

func TestReportValues(t *testing.T) {
	var b bytes.Buffer
	r, e := parsePressure(strings.NewReader("some avg10=12.5 avg60=2 avg300=3 total=2000000\n"))
	if e != nil {
		t.Fatal(e)
	}
	render(&b, Sample{Resources: map[string]Resource{"cpu": r}}, false)
	for _, v := range []string{"12.50", "2.000", "##........"} {
		if !strings.Contains(b.String(), v) {
			t.Fatal(v, b.String())
		}
	}
}
