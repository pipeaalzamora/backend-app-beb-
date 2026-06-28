package healthdata

import (
	"math"
	"testing"
)

// En la mediana OMS, el z-score debe ser ~0 y el percentil ~50.
func TestMedianGivesP50(t *testing.T) {
	// Niño, 0 meses, peso mediana = 3.3464 kg (tabla OMS wfa boys, mes 0).
	r := ComputePercentiles("M", 0, 3.3464, 0, 0)
	if r.Weight == nil {
		t.Fatal("se esperaba resultado de peso")
	}
	if math.Abs(r.Weight.ZScore) > 0.02 {
		t.Errorf("z-score esperado ~0, obtuvo %v", r.Weight.ZScore)
	}
	if math.Abs(r.Weight.Percentile-50) > 1 {
		t.Errorf("percentil esperado ~50, obtuvo %v", r.Weight.Percentile)
	}
}

// +2 SD debe dar percentil ~97.7.
func TestPlus2SD(t *testing.T) {
	// Niña, 12 meses. M y S de la tabla OMS wfa girls mes 12: M=8.9481 S=0.11806 L=-0.1683
	// Calculamos el valor en z=+2 y verificamos el percentil resultante.
	l, m, s, ok := interpLMS(indicatorWeight, "F", 12)
	if !ok {
		t.Fatal("no se encontró LMS")
	}
	// X tal que z=2: X = M * (1 + L*S*z)^(1/L)
	x := m * math.Pow(1+l*s*2, 1/l)
	r := ComputePercentiles("F", 12, x, 0, 0)
	if r.Weight == nil {
		t.Fatal("se esperaba resultado de peso")
	}
	if math.Abs(r.Weight.ZScore-2) > 0.05 {
		t.Errorf("z-score esperado ~2, obtuvo %v", r.Weight.ZScore)
	}
	if r.Weight.Percentile < 97 || r.Weight.Percentile > 98.5 {
		t.Errorf("percentil esperado ~97.7, obtuvo %v", r.Weight.Percentile)
	}
}

func TestUnknownSexReturnsEmpty(t *testing.T) {
	r := ComputePercentiles("X", 6, 7.9, 67, 43)
	if r.Weight != nil || r.Height != nil || r.Head != nil {
		t.Error("sexo desconocido no debe producir indicadores")
	}
}

func TestAgeMonthsBetween(t *testing.T) {
	months, ok := AgeMonthsBetween("2025-01-01", "2025-07-01")
	if !ok {
		t.Fatal("fechas válidas deberían parsear")
	}
	if math.Abs(months-6) > 0.2 {
		t.Errorf("esperaba ~6 meses, obtuvo %v", months)
	}
}

func TestGrowthCurvesP50MatchesMedian(t *testing.T) {
	curves := GrowthCurves("M")
	if len(curves.Weight) == 0 {
		t.Fatal("se esperaban puntos de la curva de peso")
	}
	// P50 (z=0) debe coincidir con la mediana M de la tabla OMS.
	first := curves.Weight[0]
	if math.Abs(first.P50-3.35) > 0.05 {
		t.Errorf("P50 al nacer ~3.35 kg, obtuvo %v", first.P50)
	}
	// Las bandas deben estar ordenadas P3 < P50 < P97.
	if !(first.P3 < first.P50 && first.P50 < first.P97) {
		t.Errorf("bandas desordenadas: P3=%v P50=%v P97=%v", first.P3, first.P50, first.P97)
	}
}
