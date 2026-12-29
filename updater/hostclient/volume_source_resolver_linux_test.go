//go:build linux

package hostclient

import (
	"encoding/json"
	"testing"
)

func TestDocker29NamedVolumeSourceResolution(t *testing.T) {
	var list namedVolumeMount
	if json.Unmarshal([]byte(`{"Type":"volume","Name":"data","Destination":"/app/data","RW":true}`), &list) != nil {
		t.Fatal("list")
	}
	var actual namedVolumeMount
	if json.Unmarshal([]byte(`{"Type":"volume","Name":"data","Source":"/var/lib/docker/volumes/data/_data","Destination":"/app/data","RW":true}`), &actual) != nil {
		t.Fatal("inspect")
	}
	if v, e := volumeSource(list, []namedVolumeMount{actual}); e != nil || v != actual.Source {
		t.Fatal("valid exact named volume", e)
	}
	for _, bad := range []namedVolumeMount{
		{dcMount: actual.dcMount, Name: "other"},
		{dcMount: dcMount{Type: "bind", Source: actual.Source, Destination: list.Destination, RW: true}, Name: "data"},
		{dcMount: dcMount{Type: "volume", Source: "relative", Destination: list.Destination, RW: true}, Name: "data"},
		{dcMount: dcMount{Type: "volume", Source: actual.Source, Destination: list.Destination, RW: false}, Name: "data"},
	} {
		if _, e := volumeSource(list, []namedVolumeMount{bad}); e == nil {
			t.Fatal("mismatched source accepted")
		}
	}
	if _, e := volumeSource(list, []namedVolumeMount{actual, actual}); e == nil {
		t.Fatal("duplicate target accepted")
	}
	list.Name = ""
	if _, e := volumeSource(list, []namedVolumeMount{actual}); e == nil {
		t.Fatal("unnamed volume accepted")
	}
}
