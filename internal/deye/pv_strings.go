package deye

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// PVStrings is the user's answer to a question no register answers: which solar inputs have
// panels. The zero value leaves the decision to the exporter ("auto").
type PVStrings struct {
	None bool
	Only []int
}

// ParsePVStrings accepts "auto", "none" or a list of inputs such as "1,2".
func ParsePVStrings(text string) (PVStrings, error) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "auto":
		return PVStrings{}, nil
	case "none":
		return PVStrings{None: true}, nil
	}
	var selection PVStrings
	for part := range strings.SplitSeq(text, ",") {
		input, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || input < 1 {
			return PVStrings{}, fmt.Errorf("pv strings must be auto, none or a list such as 1,2, got %q", text)
		}
		if slices.Contains(selection.Only, input) {
			return PVStrings{}, fmt.Errorf("pv strings lists input %d twice: %q", input, text)
		}
		selection.Only = append(selection.Only, input)
	}
	return selection, nil
}

// WithPVStrings returns the profile with the solar inputs this installation has. inputs is the
// number the inverter reports, or 0 when it is unknown.
func (p Profile) WithPVStrings(selection PVStrings, inputs int) (Profile, error) {
	var catalog []string
	for _, metric := range p.Metrics {
		if input := metric.Labels["string"]; input != "" && !slices.Contains(catalog, input) {
			catalog = append(catalog, input)
		}
	}
	slices.Sort(catalog)

	switch {
	case selection.None:
		p.Metrics = slices.DeleteFunc(slices.Clone(p.Metrics), func(metric Metric) bool {
			return metric.Labels["string"] != "" || metric.Name == "deye_daily_production" || metric.Name == "deye_total_production"
		})
	case len(selection.Only) > 0:
		var chosen []string
		for _, input := range selection.Only {
			label := strconv.Itoa(input)
			if !slices.Contains(catalog, label) {
				return Profile{}, fmt.Errorf("select pv strings: profile %s has no input %d, only %s", p.Name, input, strings.Join(catalog, ", "))
			}
			chosen = append(chosen, label)
		}
		p.Metrics = slices.DeleteFunc(slices.Clone(p.Metrics), func(metric Metric) bool {
			input := metric.Labels["string"]
			return input != "" && !slices.Contains(chosen, input)
		})
	case inputs > 0 && inputs < len(catalog):
		p.SparePVStrings = catalog[inputs:]
	}
	return p, nil
}
