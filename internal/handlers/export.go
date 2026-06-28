package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"babyapp/backend/internal/healthdata"
	"babyapp/backend/internal/middleware"
	"babyapp/backend/internal/models"
	"babyapp/backend/internal/repository"

	"github.com/gin-gonic/gin"
	"github.com/go-pdf/fpdf"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// ExportHandler genera el historial de salud del niño en PDF.
type ExportHandler struct{ db *repository.DB }

func NewExportHandler(db *repository.DB) *ExportHandler { return &ExportHandler{db: db} }

// HealthPDF godoc — GET /api/export/health-pdf
// Genera un PDF con el historial de salud del perfil activo (vacunas,
// crecimiento con percentiles OMS, controles y medicamentos) para llevar al
// pediatra.
func (h *ExportHandler) HealthPDF(c *gin.Context) {
	childID := resolveChildID(c, h.db, middleware.KeyChildID, middleware.KeyUserID)
	if childID == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "no hay perfil activo"})
		return
	}

	// Función premium.
	if !isPremium(c.Request.Context(), h.db, c.GetString(middleware.KeyUserID)) {
		c.JSON(http.StatusPaymentRequired, gin.H{
			"error":           "Exportar el historial en PDF es una función premium.",
			"premiumRequired": true,
		})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	child, ok := h.loadChild(ctx, childID)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "perfil no encontrado"})
		return
	}

	measurements := h.measurements(ctx, childID)
	vaccines := h.vaccines(ctx, childID)
	checkups := h.checkups(ctx, childID)
	medications := h.medications(ctx, childID)

	pdf := fpdf.New("P", "mm", "A4", "")
	tr := pdf.UnicodeTranslatorFromDescriptor("") // soporta acentos/ñ
	pdf.SetTitle("Historial de salud - "+child.Name, true)
	pdf.SetAutoPageBreak(true, 15)
	pdf.AddPage()

	writeHeader(pdf, tr, child)
	writeVaccines(pdf, tr, vaccines)
	writeGrowth(pdf, tr, child, measurements)
	writeCheckups(pdf, tr, checkups)
	writeMedications(pdf, tr, medications)
	writeFooter(pdf, tr)

	c.Header("Content-Type", "application/pdf")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="historial-%s.pdf"`, safeFilename(child.Name)))
	if err := pdf.Output(c.Writer); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no se pudo generar el PDF"})
	}
}

// ─── Secciones del PDF ─────────────────────────────────────────────────────────

func writeHeader(pdf *fpdf.Fpdf, tr func(string) string, child models.Child) {
	pdf.SetFont("Arial", "B", 18)
	pdf.CellFormat(0, 10, tr("Historial de salud infantil"), "", 1, "L", false, 0, "")
	pdf.SetFont("Arial", "", 11)
	pdf.SetTextColor(90, 90, 90)

	age := ""
	if months, ok := healthdata.AgeMonthsBetween(child.BirthDate, ""); ok {
		age = " · " + healthdata.AgeLabelMonths(int(months))
	}
	gender := map[string]string{"M": "Niño", "F": "Niña"}[child.Gender]
	pdf.CellFormat(0, 7, tr(child.Name+age), "", 1, "L", false, 0, "")
	pdf.CellFormat(0, 6, tr(fmt.Sprintf("Nacimiento: %s   Sexo: %s   Grupo sanguíneo: %s",
		formatDateES(child.BirthDate), orDash(gender), orDash(child.BloodType))), "", 1, "L", false, 0, "")
	pdf.CellFormat(0, 6, tr("Generado el "+time.Now().Format("02-01-2006 15:04")), "", 1, "L", false, 0, "")
	pdf.SetTextColor(0, 0, 0)
	pdf.Ln(4)
}

func sectionTitle(pdf *fpdf.Fpdf, tr func(string) string, title string) {
	pdf.SetFont("Arial", "B", 13)
	pdf.SetFillColor(14, 165, 233)
	pdf.SetTextColor(255, 255, 255)
	pdf.CellFormat(0, 8, tr("  "+title), "", 1, "L", true, 0, "")
	pdf.SetTextColor(0, 0, 0)
	pdf.Ln(2)
}

func writeVaccines(pdf *fpdf.Fpdf, tr func(string) string, vaccines []models.Vaccine) {
	sectionTitle(pdf, tr, "Vacunas (PNI)")
	if len(vaccines) == 0 {
		writeEmpty(pdf, tr, "Sin vacunas registradas.")
		return
	}
	pdf.SetFont("Arial", "", 10)
	for _, v := range vaccines {
		status := map[models.VaccineStatus]string{
			models.VaccineAdministered: "Aplicada",
			models.VaccinePending:      "Pendiente",
			models.VaccineSkipped:      "Omitida",
		}[v.Status]
		date := v.ScheduledDate
		if v.AdministeredDate != "" {
			date = v.AdministeredDate
		}
		line := fmt.Sprintf("• %s (%s) — %s · %s", v.Name, v.AgeLabel, status, formatDateES(date))
		pdf.MultiCell(0, 5, tr(line), "", "L", false)
	}
	pdf.Ln(3)
}

func writeGrowth(pdf *fpdf.Fpdf, tr func(string) string, child models.Child, measurements []models.Measurement) {
	sectionTitle(pdf, tr, "Crecimiento (percentiles OMS)")
	if len(measurements) == 0 {
		writeEmpty(pdf, tr, "Sin mediciones registradas.")
		return
	}
	pdf.SetFont("Arial", "", 10)
	for _, m := range measurements {
		base := fmt.Sprintf("• %s: %.1f kg, %.1f cm, PC %.1f cm",
			formatDateES(m.Date), m.WeightKg, m.HeightCm, m.HeadCircumferenceCm)
		if ageMonths, ok := healthdata.AgeMonthsBetween(child.BirthDate, m.Date); ok {
			g := healthdata.ComputePercentiles(child.Gender, ageMonths, m.WeightKg, m.HeightCm, m.HeadCircumferenceCm)
			var parts []string
			if g.Weight != nil {
				parts = append(parts, fmt.Sprintf("peso P%.0f", g.Weight.Percentile))
			}
			if g.Height != nil {
				parts = append(parts, fmt.Sprintf("talla P%.0f", g.Height.Percentile))
			}
			if g.Head != nil {
				parts = append(parts, fmt.Sprintf("PC P%.0f", g.Head.Percentile))
			}
			if len(parts) > 0 {
				base += "  [" + strings.Join(parts, ", ") + "]"
			}
		}
		pdf.MultiCell(0, 5, tr(base), "", "L", false)
	}
	pdf.Ln(3)
}

func writeCheckups(pdf *fpdf.Fpdf, tr func(string) string, checkups []models.Checkup) {
	sectionTitle(pdf, tr, "Controles médicos")
	if len(checkups) == 0 {
		writeEmpty(pdf, tr, "Sin controles registrados.")
		return
	}
	pdf.SetFont("Arial", "", 10)
	for _, ck := range checkups {
		header := fmt.Sprintf("• %s — %s", formatDateES(ck.Date), orDash(ck.Center))
		if ck.DoctorName != "" {
			header += " (" + ck.DoctorName + ")"
		}
		pdf.MultiCell(0, 5, tr(header), "", "L", false)
		if strings.TrimSpace(ck.Observations) != "" {
			pdf.SetFont("Arial", "I", 9)
			pdf.MultiCell(0, 5, tr("   "+ck.Observations), "", "L", false)
			pdf.SetFont("Arial", "", 10)
		}
	}
	pdf.Ln(3)
}

func writeMedications(pdf *fpdf.Fpdf, tr func(string) string, meds []models.Medication) {
	sectionTitle(pdf, tr, "Medicamentos")
	if len(meds) == 0 {
		writeEmpty(pdf, tr, "Sin medicamentos registrados.")
		return
	}
	pdf.SetFont("Arial", "", 10)
	for _, m := range meds {
		state := "Activo"
		if !m.Active {
			state = "Finalizado"
		}
		line := fmt.Sprintf("• %s — %s, cada %d h (%s desde %s)",
			m.Name, orDash(m.Dosage), m.FrequencyHours, state, formatDateES(m.StartDate))
		pdf.MultiCell(0, 5, tr(line), "", "L", false)
	}
	pdf.Ln(3)
}

func writeFooter(pdf *fpdf.Fpdf, tr func(string) string) {
	pdf.Ln(4)
	pdf.SetFont("Arial", "I", 8)
	pdf.SetTextColor(120, 120, 120)
	pdf.MultiCell(0, 4, tr("Documento generado por BabyApp con fines informativos. "+
		"Los percentiles se calculan con los estándares de crecimiento de la OMS (2006). "+
		"No reemplaza la evaluación de tu pediatra."), "", "L", false)
	pdf.SetTextColor(0, 0, 0)
}

func writeEmpty(pdf *fpdf.Fpdf, tr func(string) string, msg string) {
	pdf.SetFont("Arial", "I", 10)
	pdf.SetTextColor(120, 120, 120)
	pdf.CellFormat(0, 6, tr(msg), "", 1, "L", false, 0, "")
	pdf.SetTextColor(0, 0, 0)
	pdf.Ln(3)
}

// ─── Carga de datos ──────────────────────────────────────────────────────────

func (h *ExportHandler) loadChild(ctx context.Context, childID string) (models.Child, bool) {
	id, err := bson.ObjectIDFromHex(childID)
	if err != nil {
		return models.Child{}, false
	}
	var child models.Child
	if err := h.db.Collection(repository.ColChildren).FindOne(ctx, bson.M{"_id": id}).Decode(&child); err != nil {
		return models.Child{}, false
	}
	return child, true
}

func (h *ExportHandler) measurements(ctx context.Context, childID string) []models.Measurement {
	var items []models.Measurement
	h.findInto(ctx, repository.ColMeasurements, childID, bson.D{{Key: "date", Value: 1}}, &items)
	return items
}

func (h *ExportHandler) vaccines(ctx context.Context, childID string) []models.Vaccine {
	var items []models.Vaccine
	h.findInto(ctx, repository.ColVaccines, childID, bson.D{{Key: "scheduledDate", Value: 1}}, &items)
	return items
}

func (h *ExportHandler) checkups(ctx context.Context, childID string) []models.Checkup {
	var items []models.Checkup
	h.findInto(ctx, repository.ColCheckups, childID, bson.D{{Key: "date", Value: -1}}, &items)
	return items
}

func (h *ExportHandler) medications(ctx context.Context, childID string) []models.Medication {
	var items []models.Medication
	h.findInto(ctx, repository.ColMedications, childID, bson.D{{Key: "startDate", Value: -1}}, &items)
	return items
}

func (h *ExportHandler) findInto(ctx context.Context, col, childID string, sort bson.D, out any) {
	cur, err := h.db.Collection(col).Find(ctx, bson.M{"childId": childID}, options.Find().SetSort(sort))
	if err != nil {
		return
	}
	defer cur.Close(ctx)
	_ = cur.All(ctx, out)
}

// ─── Helpers ───────────────────────────────────────────────────────────────────

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func formatDateES(raw string) string {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(raw))
	if err != nil {
		if len(raw) >= 10 {
			return raw[:10]
		}
		return raw
	}
	return t.Format("02-01-2006")
}

func safeFilename(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_':
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return "perfil"
	}
	return b.String()
}
