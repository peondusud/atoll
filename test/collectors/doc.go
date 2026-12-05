// Package collectors tries Atoll's OTLP export of the metrics and the log (specs.md §23.2) on real collectors: the
// OpenTelemetry Collector, the Elastic Agent in its otel mode (EDOT) and Vector, each run in a container of its
// vendor's image, which writes what it takes in to files the test reads. Its files carry the collectors build tag:
// run them with test/collectors/run.sh, which needs only Docker.
package collectors
