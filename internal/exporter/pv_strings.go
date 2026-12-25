package exporter

import "log/slog"

// dropSpareInputs leaves out the solar inputs the inverter says it does not have. One that
// produces power exists after all, so it is published from then on.
func (e *Exporter) dropSpareInputs(values map[string]float64, logger *slog.Logger) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.spareInputs) == 0 {
		return
	}
	for key, value := range values {
		definition := e.definitions[key]
		input := definition.Labels["string"]
		if definition.Name == "deye_pv_power" && value > 0 && e.spareInputs[input] {
			delete(e.spareInputs, input)
			logger.Warn("solar input produces power although the inverter reports fewer inputs; publishing it", "string", input)
		}
	}
	for key := range values {
		if e.spareInputs[e.definitions[key].Labels["string"]] {
			delete(values, key)
		}
	}
}
