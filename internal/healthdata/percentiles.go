package healthdata

import (
	"math"
	"strings"
	"time"
)

// Indicadores OMS disponibles.
const (
	indicatorWeight = "wfa"  // weight-for-age
	indicatorHeight = "lhfa" // length/height-for-age
	indicatorHead   = "hcfa" // head circumference-for-age
)

// IndicatorResult es el resultado de un indicador antropométrico.
type IndicatorResult struct {
	ZScore       float64 `json:"zScore"`
	Percentile   float64 `json:"percentile"`
	Median       float64 `json:"median"`        // mediana OMS (P50) para esa edad/sexo
	Interpretation string `json:"interpretation"` // etiqueta legible en español
}

// GrowthResult agrupa los percentiles calculados para una medición.
type GrowthResult struct {
	AgeMonths float64          `json:"ageMonths"`
	Sex       string           `json:"sex"`
	Weight    *IndicatorResult `json:"weight,omitempty"`
	Height    *IndicatorResult `json:"height,omitempty"`
	Head      *IndicatorResult `json:"head,omitempty"`
}

// AgeMonthsBetween calcula la edad en meses (fraccional) entre dos fechas
// "YYYY-MM-DD". Usa 30.4375 días por mes (promedio del calendario gregoriano).
func AgeMonthsBetween(birthDate, atDate string) (float64, bool) {
	birth, err := time.Parse("2006-01-02", strings.TrimSpace(birthDate))
	if err != nil {
		return 0, false
	}
	at, err := time.Parse("2006-01-02", strings.TrimSpace(atDate))
	if err != nil {
		at = time.Now()
	}
	if at.Before(birth) {
		return 0, false
	}
	days := at.Sub(birth).Hours() / 24
	return days / 30.4375, true
}

// normalizeSex devuelve "M" o "F" a partir de variantes comunes.
func normalizeSex(sex string) string {
	switch strings.ToUpper(strings.TrimSpace(sex)) {
	case "M", "MALE", "NIÑO", "NINO", "H":
		return "M"
	case "F", "FEMALE", "NIÑA", "NINA":
		return "F"
	default:
		return ""
	}
}

// interpLMS busca (interpolando linealmente entre meses) los coeficientes LMS
// para un indicador, sexo y edad en meses.
func interpLMS(indicator, sex string, ageMonths float64) (l, m, s float64, ok bool) {
	table, exists := whoLMS[indicator][sex]
	if !exists || len(table) == 0 {
		return 0, 0, 0, false
	}
	if ageMonths <= float64(table[0].Month) {
		p := table[0]
		return p.L, p.M, p.S, true
	}
	last := table[len(table)-1]
	if ageMonths >= float64(last.Month) {
		return last.L, last.M, last.S, true
	}
	for i := 0; i < len(table)-1; i++ {
		lo, hi := table[i], table[i+1]
		if ageMonths >= float64(lo.Month) && ageMonths <= float64(hi.Month) {
			span := float64(hi.Month - lo.Month)
			if span == 0 {
				return lo.L, lo.M, lo.S, true
			}
			t := (ageMonths - float64(lo.Month)) / span
			return lerp(lo.L, hi.L, t), lerp(lo.M, hi.M, t), lerp(lo.S, hi.S, t), true
		}
	}
	return 0, 0, 0, false
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

// zScoreLMS aplica el método LMS de la OMS: z = ((X/M)^L - 1) / (L*S),
// o ln(X/M)/S cuando L≈0.
func zScoreLMS(value, l, m, s float64) float64 {
	if value <= 0 || m <= 0 || s == 0 {
		return 0
	}
	if math.Abs(l) < 1e-7 {
		return math.Log(value/m) / s
	}
	return (math.Pow(value/m, l) - 1) / (l * s)
}

// percentileFromZ convierte un z-score a percentil [0.1, 99.9] vía la CDF normal.
func percentileFromZ(z float64) float64 {
	p := 100 * 0.5 * math.Erfc(-z/math.Sqrt2)
	if p < 0.1 {
		return 0.1
	}
	if p > 99.9 {
		return 99.9
	}
	return math.Round(p*10) / 10
}

// interpret traduce un z-score a una etiqueta legible, según los puntos de
// corte de la OMS. Genérico (peso/talla); para perímetro cefálico aplica igual.
func interpret(indicator string, z float64) string {
	switch {
	case z < -3:
		if indicator == indicatorWeight {
			return "Muy por debajo de lo esperado — consultar al pediatra"
		}
		return "Muy por debajo del rango esperado — consultar al pediatra"
	case z < -2:
		return "Bajo el rango esperado — conviene control médico"
	case z <= 2:
		return "Dentro del rango esperado"
	case z <= 3:
		return "Sobre el rango esperado — conviene control médico"
	default:
		return "Muy por encima de lo esperado — consultar al pediatra"
	}
}

func computeIndicator(indicator, sex string, ageMonths, value float64) *IndicatorResult {
	if value <= 0 {
		return nil
	}
	l, m, s, ok := interpLMS(indicator, sex, ageMonths)
	if !ok {
		return nil
	}
	z := zScoreLMS(value, l, m, s)
	return &IndicatorResult{
		ZScore:         math.Round(z*100) / 100,
		Percentile:     percentileFromZ(z),
		Median:         math.Round(m*100) / 100,
		Interpretation: interpret(indicator, z),
	}
}

// ComputePercentiles calcula percentiles y z-scores OMS para una medición.
// sex acepta "M"/"F" (y variantes). Las medidas en 0 se ignoran.
func ComputePercentiles(sex string, ageMonths, weightKg, heightCm, headCm float64) GrowthResult {
	norm := normalizeSex(sex)
	result := GrowthResult{AgeMonths: math.Round(ageMonths*10) / 10, Sex: norm}
	if norm == "" || ageMonths < 0 {
		return result
	}
	result.Weight = computeIndicator(indicatorWeight, norm, ageMonths, weightKg)
	result.Height = computeIndicator(indicatorHeight, norm, ageMonths, heightCm)
	result.Head = computeIndicator(indicatorHead, norm, ageMonths, headCm)
	return result
}

// AgeLabelMonths expone una etiqueta de edad legible en español (p.ej. "9 meses").
func AgeLabelMonths(months int) string { return ageLabel(months) }

// ─── Curvas de referencia OMS (para graficar bandas de percentiles) ───────────

// z-scores de los percentiles estándar usados en las curvas de crecimiento.
const (
	zP3  = -1.880794
	zP15 = -1.036433
	zP50 = 0.0
	zP85 = 1.036433
	zP97 = 1.880794
)

// CurvePoint es el valor de las bandas de percentiles para una edad (en meses).
type CurvePoint struct {
	Month int     `json:"month"`
	P3    float64 `json:"p3"`
	P15   float64 `json:"p15"`
	P50   float64 `json:"p50"`
	P85   float64 `json:"p85"`
	P97   float64 `json:"p97"`
}

// GrowthCurveSet agrupa las curvas de referencia OMS por indicador.
type GrowthCurveSet struct {
	Sex    string       `json:"sex"`
	Weight []CurvePoint `json:"weight"` // kg
	Height []CurvePoint `json:"height"` // cm
	Head   []CurvePoint `json:"head"`   // cm
}

// valueForZ es la inversa del método LMS: dado un z-score devuelve la medida.
func valueForZ(l, m, s, z float64) float64 {
	if math.Abs(l) < 1e-7 {
		return m * math.Exp(s*z)
	}
	return m * math.Pow(1+l*s*z, 1/l)
}

func curveFor(indicator, sex string) []CurvePoint {
	table := whoLMS[indicator][sex]
	points := make([]CurvePoint, 0, len(table))
	round2 := func(v float64) float64 { return math.Round(v*100) / 100 }
	for _, p := range table {
		points = append(points, CurvePoint{
			Month: p.Month,
			P3:    round2(valueForZ(p.L, p.M, p.S, zP3)),
			P15:   round2(valueForZ(p.L, p.M, p.S, zP15)),
			P50:   round2(valueForZ(p.L, p.M, p.S, zP50)),
			P85:   round2(valueForZ(p.L, p.M, p.S, zP85)),
			P97:   round2(valueForZ(p.L, p.M, p.S, zP97)),
		})
	}
	return points
}

// GrowthCurves devuelve las bandas de percentiles OMS (P3..P97) por indicador,
// para graficar el crecimiento del niño contra la referencia.
func GrowthCurves(sex string) GrowthCurveSet {
	norm := normalizeSex(sex)
	if norm == "" {
		norm = "M"
	}
	return GrowthCurveSet{
		Sex:    norm,
		Weight: curveFor(indicatorWeight, norm),
		Height: curveFor(indicatorHeight, norm),
		Head:   curveFor(indicatorHead, norm),
	}
}
