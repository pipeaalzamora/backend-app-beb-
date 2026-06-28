package handlers

import (
	"bytes"
	"testing"

	"babyapp/backend/internal/models"

	"github.com/go-pdf/fpdf"
)

// Verifica que la composición del PDF no entra en pánico y produce bytes,
// incluyendo acentos/ñ vía el traductor Unicode.
func TestHealthPDFComposition(t *testing.T) {
	child := models.Child{
		Name:      "Niño Ñandú",
		BirthDate: "2024-01-15",
		Gender:    "M",
		BloodType: "O+",
	}
	measurements := []models.Measurement{
		{Date: "2024-07-15", WeightKg: 8.2, HeightCm: 68, HeadCircumferenceCm: 44},
	}
	vaccines := []models.Vaccine{
		{Name: "BCG", AgeLabel: "Recién nacido", ScheduledDate: "2024-01-15", Status: models.VaccineAdministered, AdministeredDate: "2024-01-16"},
	}
	checkups := []models.Checkup{
		{Date: "2024-07-15", Center: "CESFAM Centro", DoctorName: "Dra. Pérez", Observations: "Desarrollo normal."},
	}
	meds := []models.Medication{
		{Name: "Paracetamol", Dosage: "100 mg", FrequencyHours: 8, StartDate: "2024-07-15", Active: true},
	}

	pdf := fpdf.New("P", "mm", "A4", "")
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.AddPage()
	writeHeader(pdf, tr, child)
	writeVaccines(pdf, tr, vaccines)
	writeGrowth(pdf, tr, child, measurements)
	writeCheckups(pdf, tr, checkups)
	writeMedications(pdf, tr, meds)
	writeFooter(pdf, tr)

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		t.Fatalf("Output falló: %v", err)
	}
	if buf.Len() < 500 {
		t.Errorf("PDF demasiado pequeño (%d bytes), ¿se generó bien?", buf.Len())
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("%PDF")) {
		t.Error("la salida no tiene cabecera %PDF")
	}
}

func TestSafeFilename(t *testing.T) {
	cases := map[string]string{
		"Niño Ñandú": "nio-and", // se descartan no-ASCII; espacios -> guion
		"":           "perfil",
		"  ":         "perfil",
	}
	for in, want := range cases {
		if got := safeFilename(in); got != want {
			t.Errorf("safeFilename(%q) = %q, quería %q", in, got, want)
		}
	}
}
