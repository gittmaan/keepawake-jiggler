package platform

import (
	"reflect"
	"testing"

	"keepawake-jiggler/internal/core"
)

func TestAppNamesAreDistinctAndSortedIgnoringCase(t *testing.T) {
	targets := []core.Target{
		{App: "Safari"},
		{App: "citrix Viewer"},
		{App: "Safari", Title: "A second window"},
		{App: ""},
		{App: "   "},
		{App: "Citrix Workspace"},
		{App: "Xcode"},
	}
	want := []string{"citrix Viewer", "Citrix Workspace", "Safari", "Xcode"}
	if got := appNames(targets); !reflect.DeepEqual(got, want) {
		t.Errorf("appNames = %v, want %v", got, want)
	}
}

func TestAppNamesOfNothing(t *testing.T) {
	if got := appNames(nil); len(got) != 0 {
		t.Errorf("appNames(nil) = %v", got)
	}
}
