package challenge

import (
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestComposeLimits(t *testing.T) {
	if got := (*Resources)(nil).ComposeLimits(); got != nil {
		t.Errorf("nil resources: got %v", got)
	}
	got := (&Resources{CPU: "0.5", Memory: "128M", PIDs: 64, Disk: "1G"}).ComposeLimits()
	want := []ComposeLimit{
		{Key: "cpus", Value: "0.5", Tag: "!!float"},
		{Key: "mem_limit", Value: "128M", Tag: "!!str"},
		{Key: "pids_limit", Value: "64", Tag: "!!int"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ComposeLimits = %v, want %v", got, want)
	}
}

func TestMissingComposeLimits(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("build: .\ncpus: 2\n"), &doc); err != nil {
		t.Fatal(err)
	}
	svc := doc.Content[0]
	if !IsBuiltService(svc) {
		t.Fatal("service with build should be a built service")
	}
	missing := MissingComposeLimits(svc, (&Resources{CPU: "0.5", Memory: "64M"}).ComposeLimits())
	if len(missing) != 1 || missing[0].Key != "mem_limit" {
		t.Errorf("missing = %v, want only mem_limit", missing)
	}
}
