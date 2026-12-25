package deye

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParsePVStrings(t *testing.T) {
	for _, test := range []struct {
		text string
		want PVStrings
	}{
		{"auto", PVStrings{}}, {"AUTO", PVStrings{}},
		{" none ", PVStrings{None: true}}, {"None", PVStrings{None: true}},
		{"1,2", PVStrings{Only: []int{1, 2}}}, {" 1, 2 ", PVStrings{Only: []int{1, 2}}}, {"3", PVStrings{Only: []int{3}}},
	} {
		if got, err := ParsePVStrings(test.text); err != nil || !reflect.DeepEqual(got, test.want) {
			t.Errorf("ParsePVStrings(%q) = %+v, %v, want %+v", test.text, got, err, test.want)
		}
	}
	for _, text := range []string{"", " ", "0", "-1", "1,1", "1,,2", "1,", "one", "none,1"} {
		if got, err := ParsePVStrings(text); err == nil {
			t.Errorf("ParsePVStrings(%q) = %+v, want an error", text, got)
		}
	}
}

func metricNames(profile Profile, keep func(Metric) bool) []string {
	var keys []string
	for _, metric := range profile.Metrics {
		if keep(metric) {
			keys = append(keys, metric.SeriesKey())
		}
	}
	return keys
}

func TestWithPVStringsAuto(t *testing.T) {
	for _, test := range []struct {
		inputs int
		want   []string
	}{{3, []string{"4"}}, {1, []string{"2", "3", "4"}}, {4, nil}, {6, nil}, {0, nil}} {
		profile, err := ThreePhaseHV.WithPVStrings(PVStrings{}, test.inputs)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(profile.SparePVStrings, test.want) {
			t.Errorf("%d inputs: spare = %v, want %v", test.inputs, profile.SparePVStrings, test.want)
		}
		if len(profile.Metrics) != len(ThreePhaseHV.Metrics) {
			t.Errorf("%d inputs: %d metrics, want all %d", test.inputs, len(profile.Metrics), len(ThreePhaseHV.Metrics))
		}
	}
}

func TestWithPVStringsNone(t *testing.T) {
	solar := func(metric Metric) bool {
		return strings.HasPrefix(metric.Name, "deye_pv_") || metric.Name == "deye_daily_production" || metric.Name == "deye_total_production"
	}
	for _, catalog := range profiles {
		profile, err := catalog.WithPVStrings(PVStrings{None: true}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if left := metricNames(profile, solar); len(left) != 0 {
			t.Errorf("%s: still has %q", catalog.Name, left)
		}
		others := func(metric Metric) bool { return !solar(metric) }
		if got, want := metricNames(profile, others), metricNames(catalog, others); !slices.Equal(got, want) {
			t.Errorf("%s: other metrics changed from %q to %q", catalog.Name, want, got)
		}
	}
}

func TestWithPVStringsList(t *testing.T) {
	profile, err := ThreePhaseHV.WithPVStrings(PVStrings{Only: []int{1, 2}}, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, metric := range ThreePhaseHV.Metrics {
		input := metric.Labels["string"]
		want := input != "3" && input != "4"
		if got := slices.ContainsFunc(profile.Metrics, func(kept Metric) bool { return kept.SeriesKey() == metric.SeriesKey() }); got != want {
			t.Errorf("%s input %q kept = %v, want %v", metric.Name, input, got, want)
		}
	}
	if len(profile.SparePVStrings) != 0 {
		t.Errorf("spare = %v, want none: the user has decided", profile.SparePVStrings)
	}
	if _, err := ThreePhaseHV.WithPVStrings(PVStrings{Only: []int{1, 5}}, 3); err == nil || !strings.Contains(err.Error(), "1, 2, 3, 4") {
		t.Errorf("input 5: error = %v, want one that names inputs 1, 2, 3, 4", err)
	}
}
