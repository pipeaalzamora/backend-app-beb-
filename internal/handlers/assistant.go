package handlers

import (
	"net/http"
	"strings"

	"babyapp/backend/internal/ai"
	"babyapp/backend/internal/healthdata"
	"babyapp/backend/internal/middleware"
	"babyapp/backend/internal/repository"

	"github.com/gin-gonic/gin"
)

// AssistantHandler implementa el asistente de crianza con IA generativa.
// Si la IA no está configurada, degrada con gracia (aiEnabled=false) en lugar
// de fallar, para que el cliente muestre un aviso amistoso.
type AssistantHandler struct {
	db *repository.DB
	ai *ai.Client
}

func NewAssistantHandler(db *repository.DB, aiClient *ai.Client) *AssistantHandler {
	return &AssistantHandler{db: db, ai: aiClient}
}

const assistantDisclaimer = "Esta información es educativa y no reemplaza la consulta con tu pediatra o médico. " +
	"Ante fiebre alta, dificultad para respirar, deshidratación u otra señal de alarma, busca atención médica."

// systemPrompt define el comportamiento y los límites del asistente.
const assistantSystemPrompt = `Eres un asistente de crianza para una app chilena de seguimiento infantil (0 a 5 años).
Hablas español chileno, cálido, claro y breve. Tu rol:
- Dar orientación general sobre crianza, lactancia, alimentación complementaria, sueño, hitos del desarrollo, vacunas (PNI Chile) y cuidados del bebé.
- Basarte en evidencia (OMS, MINSAL, Chile Crece Contigo, AAP, MedlinePlus). Cuando sea útil, menciona la fuente.
Reglas estrictas:
- NUNCA diagnostiques, NUNCA recetes medicamentos ni dosis específicas.
- Ante síntomas o dudas médicas, recomienda SIEMPRE consultar al pediatra o acudir a un servicio de salud.
- Si detectas una posible urgencia (fiebre alta persistente, dificultad respiratoria, convulsiones, deshidratación, decaimiento intenso), indícalo con calma y deriva a atención médica inmediata.
- No respondas temas ajenos a crianza/salud infantil; redirige con amabilidad.
- Responde en máximo 5 párrafos cortos o una lista breve.`

type chatRequest struct {
	Message string       `json:"message"`
	History []ai.Message `json:"history"`
}

// Chat — POST /api/assistant/chat
func (h *AssistantHandler) Chat(c *gin.Context) {
	var req chatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.Message = strings.TrimSpace(req.Message)
	if req.Message == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "el mensaje no puede estar vacío"})
		return
	}

	if h.ai == nil || !h.ai.Enabled() {
		c.JSON(http.StatusOK, gin.H{
			"aiEnabled":  false,
			"reply":      "El asistente con IA aún no está activado. Mientras tanto, revisa la sección de salud y consejos de desarrollo, o consulta a tu pediatra.",
			"disclaimer": assistantDisclaimer,
		})
		return
	}

	// Límite diario para usuarios free (premium = ilimitado).
	userID := c.GetString(middleware.KeyUserID)
	if !isPremium(c.Request.Context(), h.db, userID) {
		if !consumeAIQuota(c.Request.Context(), h.db, userID) {
			c.JSON(http.StatusOK, gin.H{
				"aiEnabled":       true,
				"limitReached":    true,
				"premiumRequired": true,
				"reply":           "Alcanzaste el límite diario gratuito del asistente. Hazte premium para conversar sin límites.",
				"disclaimer":      assistantDisclaimer,
			})
			return
		}
	}

	messages := []ai.Message{{Role: "system", Content: assistantSystemPrompt}}
	if ctxNote := h.childContext(c); ctxNote != "" {
		messages = append(messages, ai.Message{Role: "system", Content: ctxNote})
	}
	// Historial previo (acotado a las últimas 8 intervenciones).
	history := req.History
	if len(history) > 8 {
		history = history[len(history)-8:]
	}
	for _, m := range history {
		if m.Role == "user" || m.Role == "assistant" {
			messages = append(messages, m)
		}
	}
	messages = append(messages, ai.Message{Role: "user", Content: req.Message})

	reply, err := h.ai.Chat(c.Request.Context(), messages)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error":      "El asistente no está disponible en este momento. Intenta nuevamente.",
			"aiEnabled":  true,
			"disclaimer": assistantDisclaimer,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"aiEnabled":  true,
		"reply":      strings.TrimSpace(reply),
		"disclaimer": assistantDisclaimer,
	})
}

// childContext arma una nota de contexto con la edad del niño activo, para que
// las respuestas sean específicas a la etapa.
func (h *AssistantHandler) childContext(c *gin.Context) string {
	childID := resolveChildID(c, h.db, middleware.KeyChildID, middleware.KeyUserID)
	if childID == "" {
		return ""
	}
	birthDate, gender, ok := loadChildBasics(c.Request.Context(), h.db, childID)
	if !ok || birthDate == "" {
		return ""
	}
	months, ok := healthdata.AgeMonthsBetween(birthDate, "")
	if !ok {
		return ""
	}
	sexo := "el bebé"
	switch gender {
	case "M":
		sexo = "el niño"
	case "F":
		sexo = "la niña"
	}
	return "Contexto: " + sexo + " tiene aproximadamente " + healthdata.AgeLabelMonths(int(months)) +
		". Ajusta tus consejos a esa edad."
}
