//go:build collectors

package collectors

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	common "go.opentelemetry.io/proto/slim/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/slim/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/slim/otlp/metrics/v1"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/metrics"
	"github.com/peondusud/atoll/internal/telemetry"
	"github.com/peondusud/atoll/internal/vectors"
)

// version is the version the export speaks for, the metrics' scope's and the resource's.
const version = "v0.1.0"

// resource is the process's, as the daemon names it (cmd/atoll).
var resource = []slog.Attr{
	slog.String("service.name", "atoll"), slog.String("service.version", version), slog.String("host.name", "collectors"),
}

// scope is the scope of the records the test logs: its own package, as the handler names the caller's.
const scope = "github.com/peondusud/atoll/test/collectors"

// record is a record of the log the test sends, and what each of its attributes is once sent, as the handler gives it
// (specs.md §23.2): a string, an int64, a float64, a bool, or a list.
type record struct {
	level    slog.Level
	body     string
	args     []any
	attrs    map[string]any
	severity int32
	text     string
}

// records has an attribute of each kind the handler gives: a name that is not UTF-8, which goes as its base64 under
// the key with _b64; a duration, in nanoseconds; a group, flattened with a dot; a list; an error, as its text.
var records = []record{
	{
		slog.LevelWarn, "a corrupt copy", []any{"disk", "t1", "path", "Films/\xffa.mkv", "chunk", 3},
		map[string]any{"disk": "t1", "path_b64": base64.StdEncoding.EncodeToString([]byte("Films/\xffa.mkv")), "chunk": int64(3)},
		13, "WARN",
	},
	{
		slog.LevelInfo, "a pass ended",
		[]any{"took", 1500 * time.Millisecond, "partial", false, "share", 0.25, "job", slog.GroupValue(slog.Int("id", 7)), "names", []string{"a", "b"}},
		map[string]any{"took": int64(1_500_000_000), "partial": false, "share": 0.25, "job.id": int64(7), "names": []any{"a", "b"}},
		9, "INFO",
	},
	{
		slog.LevelError, "a disk is missing", []any{"disk", "t2", "error", errors.New("input/output error")},
		map[string]any{"disk": "t2", "error": "input/output error"},
		17, "ERROR",
	},
}

// TestOpenTelemetryCollector sends both signals to the OpenTelemetry Collector, which writes them as it took them in,
// in OTLP's JSON (testdata/otelcol.yaml): every point of /metrics, with its unit, description, kind and value, and
// every record, with its severity and attributes, each under the process's resource.
func TestOpenTelemetryCollector(t *testing.T) {
	t.Parallel()
	otlpFiles(t, need(t, "ATOLL_OTELCOL_URL"), need(t, "ATOLL_OTELCOL_OUT"))
}

// TestElasticAgent does as TestOpenTelemetryCollector with the Elastic Agent in its otel mode, the EDOT Collector, with
// the same configuration.
func TestElasticAgent(t *testing.T) {
	t.Parallel()
	otlpFiles(t, need(t, "ATOLL_ELASTIC_URL"), need(t, "ATOLL_ELASTIC_OUT"))
}

// TestVector sends both signals to Vector's opentelemetry source, which writes each event as Vector holds it, in its
// JSON (testdata/vector.yaml): a metric event for each point of /metrics, absolute, a counter or a gauge as its family,
// its labels as tags beside the resource's and the scope's, its value a double; and a log event for each record, with
// its severity and attributes, under the process's resource. Vector keeps no unit and no description.
func TestVector(t *testing.T) {
	t.Parallel()
	base, out := need(t, "ATOLL_VECTOR_URL"), need(t, "ATOLL_VECTOR_OUT")
	rec := send(t, base)
	settled(t, func() []string {
		return append(vectorMetrics(filepath.Join(out, "metrics.json"), rec), vectorLogs(filepath.Join(out, "logs.json"))...)
	})
}

// vectorMetric is a metric event as Vector's json codec writes it.
type vectorMetric struct {
	Name    string            `json:"name"`
	Tags    map[string]string `json:"tags"`
	Kind    string            `json:"kind"`
	Gauge   *vectorValue      `json:"gauge"`
	Counter *vectorValue      `json:"counter"`
}

type vectorValue struct {
	Value float64 `json:"value"`
}

// vectorLog is a log event as Vector's opentelemetry source makes it of a record, and its json codec writes it.
type vectorLog struct {
	Attributes     map[string]any        `json:"attributes"`
	Message        string                `json:"message"`
	Resources      map[string]any        `json:"resources"`
	Scope          struct{ Name string } `json:"scope"`
	SeverityNumber int32                 `json:"severity_number"`
	SeverityText   string                `json:"severity_text"`
	Timestamp      string                `json:"timestamp"`
}

// vectorMetrics says how the metric events Vector wrote differ from /metrics: each export gives an event for each
// point, and the last of each point is read.
func vectorMetrics(file string, rec *metrics.Recorder) []string {
	lines, err := readLines(file)
	if err != nil || len(lines) == 0 {
		return []string{fmt.Sprintf("%s: nothing written: %v", file, err)}
	}
	last := map[string]vectorMetric{}
	for _, line := range lines {
		var m vectorMetric
		if err := json.Unmarshal(line, &m); err != nil {
			return []string{fmt.Sprintf("%s: %v", file, err)}
		}
		last[m.Name+"\x00"+fmt.Sprint(m.Tags)] = m
	}
	byName := map[string][]vectorMetric{}
	for _, m := range last {
		byName[m.Name] = append(byName[m.Name], m)
	}
	all, err := metrics.Families()
	if err != nil {
		return []string{err.Error()}
	}
	points := rec.Points()
	var problems []string
	for _, f := range all {
		list, events := points[f.Name], byName[f.OTelName]
		if len(events) != len(list) {
			problems = append(problems, fmt.Sprintf("%s: %d points, /metrics has %d", f.OTelName, len(events), len(list)))
		}
		for _, p := range list {
			at := slices.IndexFunc(events, func(m vectorMetric) bool { return sameLabels(f.Labels, p.Labels, labelsOf(m.Tags)) })
			if at < 0 {
				problems = append(problems, fmt.Sprintf("%s: no point for %v", f.OTelName, p.Labels))
				continue
			}
			problems = append(problems, vectorPoint(&f, &p, &events[at])...)
		}
	}
	return problems
}

func vectorPoint(f *metrics.Family, p *metrics.Point, m *vectorMetric) []string {
	value := m.Gauge
	if f.Type == "counter" {
		value = m.Counter
	}
	want := float64(p.Value)
	if p.Seconds {
		want /= 1e9
	}
	resource := map[string]string{}
	for k, v := range m.Tags {
		if name, ok := strings.CutPrefix(k, "resource."); ok {
			resource[name] = v
		}
	}
	if m.Kind != "absolute" || value == nil || value.Value != want || !sameResource(resource) ||
		m.Tags["scope.name"] != "github.com/peondusud/atoll/internal/metrics" || m.Tags["scope.version"] != version {
		return []string{fmt.Sprintf("%s %v: %+v, /metrics has %d", f.OTelName, p.Labels, m, p.Value)}
	}
	return nil
}

// labelsOf gives the tags of a metric event that are its point's labels: those of neither the resource nor the scope.
func labelsOf(tags map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range tags {
		if !strings.HasPrefix(k, "resource.") && !strings.HasPrefix(k, "scope.") {
			out[k] = v
		}
	}
	return out
}

// vectorLogs says how the log events Vector wrote differ from the records sent: each once, with its body, severity,
// time, attributes and scope, under the process's resource; JSON has a number where OTLP has an integer or a double.
func vectorLogs(file string) []string {
	lines, err := readLines(file)
	if err != nil || len(lines) == 0 {
		return []string{fmt.Sprintf("%s: nothing written: %v", file, err)}
	}
	found := map[string]int{}
	var problems []string
	for _, line := range lines {
		var e vectorLog
		if err := json.Unmarshal(line, &e); err != nil {
			return []string{fmt.Sprintf("%s: %v", file, err)}
		}
		at := slices.IndexFunc(records, func(r record) bool { return r.body == e.Message })
		if at < 0 {
			continue
		}
		want := &records[at]
		found[want.body]++
		resource := map[string]string{}
		for k, v := range e.Resources {
			resource[k] = fmt.Sprint(v)
		}
		if e.Scope.Name != scope || e.SeverityNumber != want.severity || e.SeverityText != want.text || e.Timestamp == "" ||
			!sameResource(resource) {
			problems = append(problems, fmt.Sprintf("%q: %+v", want.body, e))
		}
		if !sameAttrs(e.Attributes, asJSON(want.attrs).(map[string]any)) {
			problems = append(problems, fmt.Sprintf("%q: attributes %v, want %v", want.body, e.Attributes, want.attrs))
		}
	}
	for _, r := range records {
		if found[r.body] != 1 {
			problems = append(problems, fmt.Sprintf("%q written %d times", r.body, found[r.body]))
		}
	}
	return problems
}

// asJSON gives a value as encoding/json reads it back: every number a float64.
func asJSON(v any) any {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = asJSON(x[i])
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, item := range x {
			out[k] = asJSON(item)
		}
		return out
	}
	return v
}

func otlpFiles(t *testing.T, base, out string) {
	t.Helper()
	rec := send(t, base)
	settled(t, func() []string {
		return append(otlpMetrics(filepath.Join(out, "metrics.json"), rec), otlpLogs(filepath.Join(out, "logs.json"))...)
	})
}

// send exports, as the daemon does with [telemetry]'s two signals every second, its shortest (specs.md §23.2), the
// snapshot of the vectors that has a sample of every family, and the records: it waits for the collector to listen,
// sends for a few seconds, and stops the export, which sends what it holds.
func send(t *testing.T, base string) *metrics.Recorder {
	t.Helper()
	listening(t, base)
	rec := metrics.NewRecorder(version)
	snapshot := everyFamily(t)
	rec.Update(func(s *metrics.Snapshot) { *s = snapshot })
	logs := telemetry.NewLogs(io.Discard, resource...)
	export := telemetry.NewManager(telemetry.Options{Logs: logs, Metrics: rec, Version: version})
	settings := config.Telemetry{LogFormat: config.LogJSON, Endpoint: base, Metrics: true, Logs: true, Interval: time.Second,
		Timeout: 10 * time.Second}
	if err := export.Apply(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	log := slog.New(logs)
	for _, r := range records {
		log.Log(t.Context(), r.level, r.body, r.args...)
	}
	time.Sleep(3 * time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := export.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	return rec
}

// everyFamily is the snapshot of conformance/vectors/metrics.json that has a sample of every family.
func everyFamily(t *testing.T) metrics.Snapshot {
	t.Helper()
	type vector struct {
		Note     string           `json:"note"`
		Snapshot metrics.Snapshot `json:"snapshot"`
		Text     string           `json:"text"`
	}
	all := families(t)
	for _, v := range vectors.Load[vector](t, "metrics.json") {
		points := metrics.Points(&v.Snapshot)
		if !slices.ContainsFunc(all, func(f metrics.Family) bool { return len(points[f.Name]) == 0 }) {
			return v.Snapshot
		}
	}
	t.Fatal("no case of conformance/vectors/metrics.json has a sample of every family")
	return metrics.Snapshot{}
}

func families(t *testing.T) []metrics.Family {
	t.Helper()
	list, err := metrics.Families()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// listening waits for the collector to take connections, as one starts in a few seconds, the Elastic Agent in more.
func listening(t *testing.T, base string) {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(time.Second) {
		conn, err := dialer.DialContext(t.Context(), "tcp", u.Host)
		if err == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s takes no connection: %v", base, err)
		}
	}
}

// settled waits, a minute at most, for what the collector wrote to hold what was sent: check says what does not yet.
func settled(t *testing.T, check func() []string) {
	t.Helper()
	var problems []string
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
		if problems = check(); len(problems) == 0 {
			return
		}
	}
	for _, p := range problems {
		t.Error(p)
	}
}

// otlpMetrics says how the last export of the metrics a collector wrote differs from /metrics: each family that has a
// sample, under its OpenTelemetry name, with its unit and description, a cumulative monotonic sum for a counter and a
// gauge otherwise, and each point with its labels and value, seconds as a double; under the process's resource and the
// metrics' scope (specs.md §23.1, §23.2).
func otlpMetrics(file string, rec *metrics.Recorder) []string {
	lines, err := readLines(file)
	if err != nil || len(lines) == 0 {
		return []string{fmt.Sprintf("%s: nothing written: %v", file, err)}
	}
	var last metricspb.MetricsData
	if err := protojson.Unmarshal(lines[len(lines)-1], &last); err != nil {
		return []string{fmt.Sprintf("%s: %v", file, err)}
	}
	if len(last.ResourceMetrics) != 1 {
		return []string{fmt.Sprintf("%s: %d resources in the last export", file, len(last.ResourceMetrics))}
	}
	rm := last.ResourceMetrics[0]
	var problems []string
	if got := attrsOf(rm.Resource.GetAttributes()); !sameResource(got) {
		problems = append(problems, fmt.Sprintf("metrics: resource %v", got))
	}
	if len(rm.ScopeMetrics) != 1 || rm.ScopeMetrics[0].Scope.GetName() != "github.com/peondusud/atoll/internal/metrics" ||
		rm.ScopeMetrics[0].Scope.GetVersion() != version {
		return append(problems, fmt.Sprintf("metrics: scopes %v", rm.ScopeMetrics))
	}
	sent := map[string]*metricspb.Metric{}
	for _, m := range rm.ScopeMetrics[0].Metrics {
		sent[m.Name] = m
	}
	points := rec.Points()
	all, err := metrics.Families()
	if err != nil {
		return []string{err.Error()}
	}
	for _, f := range all {
		problems = append(problems, otlpFamily(&f, sent[f.OTelName], points[f.Name])...)
	}
	return problems
}

func otlpFamily(f *metrics.Family, m *metricspb.Metric, list []metrics.Point) []string {
	if m == nil {
		return []string{fmt.Sprintf("%s: not written", f.OTelName)}
	}
	var problems []string
	if m.Unit != f.Unit || m.Description != f.Help {
		problems = append(problems, fmt.Sprintf("%s: unit %q, description %q", f.OTelName, m.Unit, m.Description))
	}
	var data []*metricspb.NumberDataPoint
	switch f.Type {
	case "counter":
		sum := m.GetSum()
		if sum == nil || !sum.IsMonotonic || sum.AggregationTemporality != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE {
			return append(problems, fmt.Sprintf("%s: no cumulative monotonic sum: %v", f.OTelName, m))
		}
		data = sum.DataPoints
	default:
		if m.GetGauge() == nil {
			return append(problems, fmt.Sprintf("%s: no gauge: %v", f.OTelName, m))
		}
		data = m.GetGauge().DataPoints
	}
	if len(data) != len(list) {
		problems = append(problems, fmt.Sprintf("%s: %d points, /metrics has %d", f.OTelName, len(data), len(list)))
	}
	for _, p := range list {
		at := slices.IndexFunc(data, func(d *metricspb.NumberDataPoint) bool { return sameLabels(f.Labels, p.Labels, attrsOf(d.Attributes)) })
		switch {
		case at < 0:
			problems = append(problems, fmt.Sprintf("%s: no point for %v", f.OTelName, p.Labels))
		case p.Seconds && data[at].GetAsDouble() != float64(p.Value)/1e9, !p.Seconds && data[at].GetAsInt() != p.Value:
			problems = append(problems, fmt.Sprintf("%s %v: %v, /metrics has %d", f.OTelName, p.Labels, data[at], p.Value))
		}
	}
	return problems
}

// otlpLogs says how the records a collector wrote differ from those sent: each once, with its body, severity, time,
// attributes and scope, under the process's resource.
func otlpLogs(file string) []string {
	lines, err := readLines(file)
	if err != nil || len(lines) == 0 {
		return []string{fmt.Sprintf("%s: nothing written: %v", file, err)}
	}
	found := map[string]int{}
	var problems []string
	for _, line := range lines {
		var d logspb.LogsData
		if err := protojson.Unmarshal(line, &d); err != nil {
			return []string{fmt.Sprintf("%s: %v", file, err)}
		}
		for _, rl := range d.ResourceLogs {
			if got := attrsOf(rl.Resource.GetAttributes()); !sameResource(got) {
				problems = append(problems, fmt.Sprintf("logs: resource %v", got))
			}
			for _, sl := range rl.ScopeLogs {
				for _, lr := range sl.LogRecords {
					at := slices.IndexFunc(records, func(r record) bool { return r.body == lr.Body.GetStringValue() })
					if at < 0 {
						continue
					}
					found[records[at].body]++
					problems = append(problems, otlpRecord(&records[at], sl.Scope.GetName(), lr)...)
				}
			}
		}
	}
	for _, r := range records {
		if found[r.body] != 1 {
			problems = append(problems, fmt.Sprintf("%q written %d times", r.body, found[r.body]))
		}
	}
	return problems
}

func otlpRecord(want *record, scopeName string, lr *logspb.LogRecord) []string {
	var problems []string
	if scopeName != scope || lr.SeverityNumber != logspb.SeverityNumber(want.severity) || lr.SeverityText != want.text || lr.TimeUnixNano == 0 {
		problems = append(problems, fmt.Sprintf("%q: scope %q, severity %v %q, time %d", want.body, scopeName, lr.SeverityNumber, lr.SeverityText, lr.TimeUnixNano))
	}
	got := map[string]any{}
	for _, kv := range lr.Attributes {
		got[kv.Key] = anyOf(kv.Value)
	}
	if !sameAttrs(got, want.attrs) {
		problems = append(problems, fmt.Sprintf("%q: attributes %v, want %v", want.body, got, want.attrs))
	}
	return problems
}

// anyOf gives an attribute's value as a Go value: a string, an int64, a float64, a bool, or a list of those.
func anyOf(v *common.AnyValue) any {
	switch x := v.GetValue().(type) {
	case *common.AnyValue_StringValue:
		return x.StringValue
	case *common.AnyValue_IntValue:
		return x.IntValue
	case *common.AnyValue_DoubleValue:
		return x.DoubleValue
	case *common.AnyValue_BoolValue:
		return x.BoolValue
	case *common.AnyValue_ArrayValue:
		list := []any{}
		for _, item := range x.ArrayValue.GetValues() {
			list = append(list, anyOf(item))
		}
		return list
	}
	return fmt.Sprintf("unexpected %v", protojson.Format(v))
}

func sameAttrs(got, want map[string]any) bool {
	if len(got) != len(want) {
		return false
	}
	for k, w := range want {
		g, ok := got[k]
		if !ok || fmt.Sprintf("%#v", g) != fmt.Sprintf("%#v", w) {
			return false
		}
	}
	return true
}

func attrsOf(list []*common.KeyValue) map[string]string {
	out := map[string]string{}
	for _, kv := range list {
		out[kv.Key] = kv.Value.GetStringValue()
	}
	return out
}

// sameResource says whether a resource is the process's: a collector may add attributes of its own.
func sameResource(got map[string]string) bool {
	for _, a := range resource {
		if got[a.Key] != a.Value.String() {
			return false
		}
	}
	return true
}

// sameLabels says whether a point's attributes are a sample's labels, and nothing else.
func sameLabels(names, values []string, got map[string]string) bool {
	for i, name := range names {
		if v, ok := got[name]; !ok || v != values[i] {
			return false
		}
	}
	return len(got) == len(names)
}

// readLines reads a file a collector writes, one JSON document a line; a line it has not ended yet is left out.
func readLines(file string) ([][]byte, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	parts := bytes.Split(data, []byte("\n"))
	// The last part follows the last line feed: empty, or a line not ended yet.
	parts = parts[:len(parts)-1]
	var lines [][]byte
	for _, line := range parts {
		if line = bytes.TrimSpace(line); len(line) > 0 {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

func need(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Skipf("%s is not set: test/collectors/run.sh sets it", name)
	}
	return v
}
