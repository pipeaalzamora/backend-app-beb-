package handlers

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"babyapp/backend/internal/config"
	"babyapp/backend/internal/middleware"
	"babyapp/backend/internal/repository"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// IntegrationsHandler agrupa las integraciones Chile-first:
// productos (Mercado Libre / Walmart / eBay), salud (MedlinePlus),
// seguridad (CPSC recalls) y noticias (GNews).
//
// Todas las llamadas se hacen desde el backend para mantener las API keys
// fuera del frontend/móvil y centralizar caché + manejo de errores.
type IntegrationsHandler struct {
	cfg    *config.Config
	db     *repository.DB
	client *http.Client

	mu          sync.Mutex
	ebayToken   string
	ebayTokenEx time.Time
}

// NewIntegrationsHandler crea el handler con la config y la DB.
func NewIntegrationsHandler(cfg *config.Config, db *repository.DB) *IntegrationsHandler {
	return &IntegrationsHandler{
		cfg:    cfg,
		db:     db,
		client: &http.Client{Timeout: 20 * time.Second},
	}
}

// mlTokenDoc es el token OAuth de un usuario para Mercado Libre.
type mlTokenDoc struct {
	UserID       string    `bson:"userId"`
	AccessToken  string    `bson:"accessToken"`
	RefreshToken string    `bson:"refreshToken"`
	ExpiresAt    time.Time `bson:"expiresAt"`
	MLUserID     int64     `bson:"mlUserId"`
	UpdatedAt    time.Time `bson:"updatedAt"`
}

// ─── Tipos de respuesta ───────────────────────────────────────────────────────

// Product es un producto normalizado de cualquier marketplace.
type Product struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Price      float64 `json:"price"`
	Currency   string  `json:"currency"`
	Thumbnail  string  `json:"thumbnail"`
	Permalink  string  `json:"permalink"`
	Condition  string  `json:"condition,omitempty"`
	Seller     string  `json:"seller,omitempty"`
	FreeShip   bool    `json:"freeShipping"`
	Source     string  `json:"source"` // mercadolibre | walmart | ebay
}

// HealthTopic es un tema de salud de MedlinePlus.
type HealthTopic struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Summary string `json:"summary"`
}

// Recall es una alerta de producto retirado (CPSC).
type Recall struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Date        string `json:"date"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Hazards     string `json:"hazards,omitempty"`
}

// NewsArticle es un artículo de GNews.
type NewsArticle struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Image       string `json:"image,omitempty"`
	Source      string `json:"source"`
	PublishedAt string `json:"publishedAt"`
}

// ─── Productos: Mercado Libre (principal) ──────────────────────────────────────

// Products godoc — GET /api/integrations/products?q=cuna&limit=20&source=mercadolibre
func (h *IntegrationsHandler) Products(c *gin.Context) {
	query := strings.TrimSpace(c.Query("q"))
	if query == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "el parámetro 'q' es obligatorio"})
		return
	}
	limit := parseLimit(c.Query("limit"))
	source := strings.ToLower(c.DefaultQuery("source", "mercadolibre"))

	switch source {
	case "walmart":
		h.productsWalmart(c, query, limit)
	case "ebay":
		h.productsEbay(c, query, limit)
	default:
		h.productsMercadoLibre(c, query, limit)
	}
}

func (h *IntegrationsHandler) productsMercadoLibre(c *gin.Context, query string, limit int) {
	if h.cfg.MLClientID == "" || h.cfg.MLClientSecret == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "Mercado Libre no está configurado. Define ML_CLIENT_ID y ML_CLIENT_SECRET en el .env",
		})
		return
	}

	token, err := h.mlUserAccessToken(c.Request.Context(), c.GetString(middleware.KeyUserID))
	if err != nil {
		// El usuario no ha conectado su cuenta de Mercado Libre todavía.
		c.JSON(http.StatusConflict, gin.H{
			"error":          "Conecta tu cuenta de Mercado Libre para buscar productos.",
			"needsMLConnect": true,
			"connectUrl":     "/api/integrations/ml/connect",
		})
		return
	}

	// MLC = sitio Chile
	endpoint := fmt.Sprintf("https://api.mercadolibre.com/sites/MLC/search?q=%s&limit=%d",
		url.QueryEscape(query), limit)

	var raw struct {
		Results []struct {
			ID         string  `json:"id"`
			Title      string  `json:"title"`
			Price      float64 `json:"price"`
			Currency   string  `json:"currency_id"`
			Thumbnail  string  `json:"thumbnail"`
			Permalink  string  `json:"permalink"`
			Condition  string  `json:"condition"`
			Shipping   struct {
				FreeShipping bool `json:"free_shipping"`
			} `json:"shipping"`
			Seller struct {
				Nickname string `json:"nickname"`
			} `json:"seller"`
		} `json:"results"`
	}

	if err := h.getJSONAuth(c.Request.Context(), endpoint, token, &raw); err != nil {
		// Mercado Libre bloqueó el endpoint público de búsqueda para apps que
		// solo usan client_credentials (requiere Authorization Code flow con
		// autorización del usuario). Devolvemos un mensaje claro.
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "Mercado Libre requiere autorización de usuario (OAuth) para buscar productos. " +
				"La búsqueda pública con client_credentials fue restringida por Mercado Libre.",
		})
		return
	}

	products := make([]Product, 0, len(raw.Results))
	for _, r := range raw.Results {
		thumb := strings.Replace(r.Thumbnail, "http://", "https://", 1)
		products = append(products, Product{
			ID:        r.ID,
			Title:     r.Title,
			Price:     r.Price,
			Currency:  r.Currency,
			Thumbnail: thumb,
			Permalink: r.Permalink,
			Condition: r.Condition,
			Seller:    r.Seller.Nickname,
			FreeShip:  r.Shipping.FreeShipping,
			Source:    "mercadolibre",
		})
	}

	c.JSON(http.StatusOK, listResponse{
		Source: SourceInfo{
			Name:       "Mercado Libre Chile (MLC)",
			URL:        "https://www.mercadolibre.cl",
			FetchedAt:  time.Now(),
			Disclaimer: "Precios y stock referenciales; verificar en la publicación del vendedor.",
		},
		Count: len(products),
		Items: products,
	})
}

func (h *IntegrationsHandler) productsWalmart(c *gin.Context, query string, limit int) {
	if h.cfg.WalmartAPIKey == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "Walmart Chile no está configurado. Define WALMART_API_KEY en el .env",
		})
		return
	}
	// Walmart Chile Marketplace requiere onboarding de seller; se deja el
	// punto de integración listo. Mientras no haya catálogo, respondemos vacío.
	c.JSON(http.StatusOK, listResponse{
		Source: SourceInfo{
			Name:      "Walmart Chile Marketplace",
			URL:       "https://www.lider.cl",
			FetchedAt: time.Now(),
			Disclaimer: "Integración disponible solo con credenciales de seller de Walmart Chile.",
		},
		Count: 0,
		Items: []Product{},
	})
}

func (h *IntegrationsHandler) productsEbay(c *gin.Context, query string, limit int) {
	if h.cfg.EbayClientID == "" || h.cfg.EbayClientSecret == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "eBay no está configurado. Define EBAY_CLIENT_ID y EBAY_CLIENT_SECRET en el .env",
		})
		return
	}

	token, err := h.ebayTokenFetch(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "no se pudo autenticar con eBay"})
		return
	}

	endpoint := fmt.Sprintf("https://api.ebay.com/buy/browse/v1/item_summary/search?q=%s&limit=%d",
		url.QueryEscape(query), limit)

	var raw struct {
		ItemSummaries []struct {
			ItemID string `json:"itemId"`
			Title  string `json:"title"`
			Price  struct {
				Value    string `json:"value"`
				Currency string `json:"currency"`
			} `json:"price"`
			Image struct {
				ImageURL string `json:"imageUrl"`
			} `json:"image"`
			ItemWebURL  string `json:"itemWebUrl"`
			Condition   string `json:"condition"`
			Seller      struct {
				Username string `json:"username"`
			} `json:"seller"`
		} `json:"itemSummaries"`
	}

	if err := h.getJSONAuth(c.Request.Context(), endpoint, token, &raw); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "no se pudo consultar eBay"})
		return
	}

	products := make([]Product, 0, len(raw.ItemSummaries))
	for _, r := range raw.ItemSummaries {
		var price float64
		fmt.Sscanf(r.Price.Value, "%f", &price)
		products = append(products, Product{
			ID:        r.ItemID,
			Title:     r.Title,
			Price:     price,
			Currency:  r.Price.Currency,
			Thumbnail: r.Image.ImageURL,
			Permalink: r.ItemWebURL,
			Condition: r.Condition,
			Seller:    r.Seller.Username,
			Source:    "ebay",
		})
	}

	c.JSON(http.StatusOK, listResponse{
		Source: SourceInfo{
			Name:       "eBay Browse API",
			URL:        "https://www.ebay.com",
			FetchedAt:  time.Now(),
			Disclaimer: "Catálogo global; puede no tener envío a Chile.",
		},
		Count: len(products),
		Items: products,
	})
}

// ─── Salud: MedlinePlus (español, sin key) ─────────────────────────────────────

// HealthTopics godoc — GET /api/integrations/health-topics?q=fiebre
func (h *IntegrationsHandler) HealthTopics(c *gin.Context) {
	query := strings.TrimSpace(c.Query("q"))
	if query == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "el parámetro 'q' es obligatorio"})
		return
	}
	limit := parseLimit(c.Query("limit"))

	// db=healthTopicsSpanish devuelve contenido en español
	endpoint := fmt.Sprintf(
		"https://wsearch.nlm.nih.gov/ws/query?db=healthTopicsSpanish&term=%s&retmax=%d",
		url.QueryEscape(query), limit)

	resp, err := h.get(c.Request.Context(), endpoint)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "no se pudo consultar MedlinePlus"})
		return
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "respuesta inválida de MedlinePlus"})
		return
	}

	topics := parseMedlinePlus(body)
	topics = limitItems(topics, limit)

	c.JSON(http.StatusOK, listResponse{
		Source: SourceInfo{
			Name:       "MedlinePlus en español (NLM/NIH)",
			URL:        "https://medlineplus.gov/spanish/",
			FetchedAt:  time.Now(),
			Disclaimer: "Información educativa; no reemplaza la consulta con tu pediatra.",
		},
		Count: len(topics),
		Items: topics,
	})
}

// medlineResponse mapea el XML de MedlinePlus.
type medlineResponse struct {
	XMLName xml.Name `xml:"nlmSearchResult"`
	Docs    []struct {
		URL     string `xml:"url,attr"`
		Content []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:",chardata"`
		} `xml:"content"`
	} `xml:"list>document"`
}

func parseMedlinePlus(body []byte) []HealthTopic {
	var parsed medlineResponse
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return []HealthTopic{}
	}

	topics := make([]HealthTopic, 0, len(parsed.Docs))
	for _, doc := range parsed.Docs {
		topic := HealthTopic{URL: strings.TrimSpace(doc.URL)}
		for _, content := range doc.Content {
			switch content.Name {
			case "title":
				topic.Title = stripHTML(content.Value)
			case "FullSummary":
				topic.Summary = stripHTML(content.Value)
			case "altTitle":
				if topic.Title == "" {
					topic.Title = stripHTML(content.Value)
				}
			}
		}
		if topic.Title != "" {
			topics = append(topics, topic)
		}
	}
	return topics
}

// ─── Seguridad: CPSC Recalls (sin key) ─────────────────────────────────────────

// babyRecallKeywords filtra recalls relevantes para bebés/maternidad.
var babyRecallKeywords = []string{
	"baby", "infant", "toddler", "child", "children", "kid", "nursery",
	"stroller", "crib", "cradle", "bassinet", "car seat", "carseat",
	"high chair", "highchair", "playpen", "pacifier", "bottle", "teether",
	"diaper", "swaddle", "sleeper", "rocker", "bouncer", "walker", "carrier",
	"toy", "rattle", "monitor", "feeding", "booster",
}

// hazardTranslations traduce los peligros estándar de CPSC al español.
var hazardTranslations = map[string]string{
	"Choking":               "Riesgo de asfixia por objetos pequeños",
	"Choking Hazard":        "Riesgo de asfixia",
	"Suffocation":           "Riesgo de asfixia/sofocación",
	"Fall":                  "Riesgo de caída",
	"Fall Hazard":           "Riesgo de caída",
	"Laceration":            "Riesgo de cortes",
	"Strangulation":         "Riesgo de estrangulamiento",
	"Entrapment":            "Riesgo de atrapamiento",
	"Fire":                  "Riesgo de incendio",
	"Burn":                  "Riesgo de quemaduras",
	"Fire/Burn":             "Riesgo de incendio/quemaduras",
	"Lead":                  "Exposición a plomo (tóxico)",
	"Lead Poisoning":        "Intoxicación por plomo",
	"Poisoning":             "Riesgo de intoxicación",
	"Chemical":              "Riesgo químico",
	"Drowning":              "Riesgo de ahogamiento",
	"Injury":                "Riesgo de lesión",
	"Impact":                "Riesgo de impacto",
	"Electric Shock":        "Riesgo de descarga eléctrica",
	"Electrocution":         "Riesgo de electrocución",
	"Aspiration":            "Riesgo de aspiración",
	"Ingestion":             "Riesgo de ingestión",
	"Tip-over":              "Riesgo de volcamiento",
	"Magnet":                "Riesgo por imanes (ingestión)",
}

func translateHazard(name string) string {
	if es, ok := hazardTranslations[strings.TrimSpace(name)]; ok {
		return es
	}
	// Coincidencia parcial por palabra clave
	lower := strings.ToLower(name)
	for en, es := range hazardTranslations {
		if strings.Contains(lower, strings.ToLower(en)) {
			return es
		}
	}
	return name // si no hay traducción, dejar original
}

// formatRecallDate convierte "2025-11-20T00:00:00" a "20-11-2025".
func formatRecallDate(raw string) string {
	if len(raw) < 10 {
		return raw
	}
	t, err := time.Parse("2006-01-02", raw[:10])
	if err != nil {
		return raw[:10]
	}
	return t.Format("02-01-2006")
}

// Recalls godoc — GET /api/integrations/recalls?q=stroller&limit=20
// Devuelve alertas de productos retirados relevantes para bebés, con peligros
// traducidos al español.
func (h *IntegrationsHandler) Recalls(c *gin.Context) {
	limit := parseLimit(c.Query("limit"))
	query := strings.TrimSpace(c.Query("q"))

	endpoint := "https://www.saferproducts.gov/RestWebServices/Recall?format=json"
	if query != "" {
		endpoint += "&RecallTitle=" + url.QueryEscape(query)
	} else {
		// Sin query: traer recalls de la categoría infantil/nursery
		endpoint += "&RecallTitle=infant"
	}

	var raw []struct {
		RecallID     int    `json:"RecallID"`
		RecallNumber string `json:"RecallNumber"`
		RecallDate   string `json:"RecallDate"`
		Title        string `json:"Title"`
		Description  string `json:"Description"`
		URL          string `json:"URL"`
		Hazards      []struct {
			Name string `json:"Name"`
		} `json:"Hazards"`
	}

	if err := h.getJSON(c.Request.Context(), endpoint, &raw); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "no se pudo consultar CPSC"})
		return
	}

	recalls := make([]Recall, 0, len(raw))
	for _, r := range raw {
		// Filtrar solo lo relevante para bebés cuando no hay query específica
		if query == "" && !isBabyRelated(r.Title+" "+r.Description) {
			continue
		}
		hazards := make([]string, 0, len(r.Hazards))
		for _, hz := range r.Hazards {
			hazards = append(hazards, translateHazard(hz.Name))
		}
		recalls = append(recalls, Recall{
			ID:          r.RecallNumber,
			Title:       r.Title,
			Date:        formatRecallDate(r.RecallDate),
			URL:         r.URL,
			Description: stripHTML(r.Description),
			Hazards:     strings.Join(hazards, ", "),
		})
	}
	recalls = limitItems(recalls, limit)

	c.JSON(http.StatusOK, listResponse{
		Source: SourceInfo{
			Name:       "CPSC Recalls (EE.UU.)",
			URL:        "https://www.cpsc.gov/Recalls",
			FetchedAt:  time.Now(),
			Disclaimer: "Alertas de productos retirados en EE.UU. Los peligros están traducidos al español; el detalle completo puede estar en inglés. Muchas marcas llegan a Chile vía importación.",
		},
		Count: len(recalls),
		Items: recalls,
	})
}

// isBabyRelated indica si un texto menciona productos de bebé/maternidad.
func isBabyRelated(text string) bool {
	lower := strings.ToLower(text)
	for _, kw := range babyRecallKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// ─── Noticias: GNews (requiere key) ────────────────────────────────────────────

// maternityKeywords restringe las noticias a maternidad/crianza/bebés.
var maternityKeywords = []string{
	"bebé", "bebe", "bebés", "bebes", "guagua", "guaguas", "lactancia",
	"embarazo", "embarazada", "maternidad", "paternidad", "crianza",
	"recién nacido", "recien nacido", "pediatr", "vacuna", "parto",
	"posparto", "postparto", "puerperio", "amamant", "infantil",
	"niño", "niña", "niños", "niñas", "hijo", "hija", "prenatal",
	"matern", "preescolar", "pañal", "cuna", "sala cuna", "jardín infantil",
}

// matchesMaternity indica si un texto trata de maternidad/bebés.
func matchesMaternity(text string) bool {
	lower := normalizeSearch(text)
	for _, kw := range maternityKeywords {
		if strings.Contains(lower, normalizeSearch(kw)) {
			return true
		}
	}
	return false
}

// News godoc — GET /api/integrations/news?q=lactancia&limit=10
// Combina GNews (es/Chile) con el RSS de BioBío, filtrando SIEMPRE por temas de
// maternidad, crianza y bebés.
func (h *IntegrationsHandler) News(c *gin.Context) {
	limit := parseLimit(c.Query("limit"))
	query := strings.TrimSpace(c.Query("q"))

	articles := make([]NewsArticle, 0, 32)

	// 1) GNews (si hay key). Forzamos el contexto de maternidad en la query.
	if h.cfg.GNewsAPIKey != "" {
		gq := query
		if gq == "" {
			gq = "bebé OR maternidad OR crianza OR lactancia OR embarazo"
		} else {
			gq = gq + " bebé maternidad"
		}
		max := limit
		if max > 25 {
			max = 25
		}
		endpoint := fmt.Sprintf(
			"https://gnews.io/api/v4/search?q=%s&lang=es&country=cl&max=%d&token=%s",
			url.QueryEscape(gq), max, url.QueryEscape(h.cfg.GNewsAPIKey))

		var raw struct {
			Articles []struct {
				Title       string `json:"title"`
				Description string `json:"description"`
				URL         string `json:"url"`
				Image       string `json:"image"`
				PublishedAt string `json:"publishedAt"`
				Source      struct {
					Name string `json:"name"`
				} `json:"source"`
			} `json:"articles"`
		}
		if err := h.getJSON(c.Request.Context(), endpoint, &raw); err == nil {
			for _, a := range raw.Articles {
				if !matchesMaternity(a.Title + " " + a.Description) {
					continue
				}
				articles = append(articles, NewsArticle{
					Title:       a.Title,
					Description: a.Description,
					URL:         a.URL,
					Image:       a.Image,
					Source:      a.Source.Name,
					PublishedAt: a.PublishedAt,
				})
			}
		}
	}

	// 2) RSS de BioBío Chile (sin key), filtrado por maternidad.
	if rss := h.fetchBioBioNews(c.Request.Context()); len(rss) > 0 {
		for _, a := range rss {
			if query != "" && !strings.Contains(normalizeSearch(a.Title+" "+a.Description), normalizeSearch(query)) {
				continue
			}
			articles = append(articles, a)
		}
	}

	// Dedup por URL
	seen := map[string]bool{}
	deduped := make([]NewsArticle, 0, len(articles))
	for _, a := range articles {
		if a.URL == "" || seen[a.URL] {
			continue
		}
		seen[a.URL] = true
		deduped = append(deduped, a)
	}
	deduped = limitItems(deduped, limit)

	c.JSON(http.StatusOK, listResponse{
		Source: SourceInfo{
			Name:       "GNews + BioBío Chile (maternidad)",
			URL:        "https://www.biobiochile.cl",
			FetchedAt:  time.Now(),
			Disclaimer: "Noticias filtradas por temas de maternidad y crianza. Las fuentes son medios chilenos.",
		},
		Count: len(deduped),
		Items: deduped,
	})
}

// rssFeed mapea un feed RSS 2.0 genérico.
type rssFeed struct {
	XMLName xml.Name `xml:"rss"`
	Channel struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
			PubDate     string `xml:"pubDate"`
		} `xml:"item"`
	} `xml:"channel"`
}

// fetchBioBioNews obtiene y filtra el RSS de BioBío por maternidad.
func (h *IntegrationsHandler) fetchBioBioNews(ctx context.Context) []NewsArticle {
	resp, err := h.get(ctx, "https://feeds.feedburner.com/biobiochile")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	var feed rssFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil
	}

	out := make([]NewsArticle, 0, len(feed.Channel.Items))
	for _, item := range feed.Channel.Items {
		desc := stripHTML(item.Description)
		if !matchesMaternity(item.Title + " " + desc) {
			continue
		}
		out = append(out, NewsArticle{
			Title:       strings.TrimSpace(item.Title),
			Description: desc,
			URL:         strings.TrimSpace(item.Link),
			Source:      "BioBío Chile",
			PublishedAt: parseRSSDate(item.PubDate),
		})
	}
	return out
}

// parseRSSDate convierte fechas RFC1123 de RSS a YYYY-MM-DD.
func parseRSSDate(raw string) string {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, "Mon, 02 Jan 2006 15:04:05 -0700"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return raw
}

// ─── OAuth de usuario: Mercado Libre (Authorization Code flow) ─────────────────

// MLConnect godoc — GET /api/integrations/ml/connect
// Devuelve la URL de autorización a la que el usuario debe ir para conectar su
// cuenta de Mercado Libre. El "state" lleva el userID para asociar el callback.
func (h *IntegrationsHandler) MLConnect(c *gin.Context) {
	if h.cfg.MLClientID == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Mercado Libre no está configurado"})
		return
	}
	userID := c.GetString(middleware.KeyUserID)

	authURL := fmt.Sprintf(
		"https://auth.mercadolibre.cl/authorization?response_type=code&client_id=%s&redirect_uri=%s&state=%s",
		url.QueryEscape(h.cfg.MLClientID),
		url.QueryEscape(h.cfg.MLRedirectURI),
		url.QueryEscape(userID),
	)
	c.JSON(http.StatusOK, gin.H{"authUrl": authURL})
}

// MLCallback godoc — GET /api/integrations/ml/callback?code=...&state=userID
// Mercado Libre redirige aquí tras autorizar. Intercambia el code por tokens
// y los persiste asociados al usuario (state). Esta ruta NO usa auth Firebase
// porque ML redirige directo al browser sin nuestro header.
func (h *IntegrationsHandler) MLCallback(c *gin.Context) {
	code := c.Query("code")
	userID := c.Query("state")
	if code == "" || userID == "" {
		c.String(http.StatusBadRequest, "Falta code o state en el callback de Mercado Libre.")
		return
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", h.cfg.MLClientID)
	form.Set("client_secret", h.cfg.MLClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", h.cfg.MLRedirectURI)

	tok, err := h.mlExchangeToken(c.Request.Context(), form)
	if err != nil {
		c.String(http.StatusBadGateway, "No se pudo conectar con Mercado Libre. Intenta nuevamente.")
		return
	}

	doc := mlTokenDoc{
		UserID:       userID,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(tok.ExpiresIn-60) * time.Second),
		MLUserID:     tok.UserID,
		UpdatedAt:    time.Now(),
	}
	if err := h.saveMLToken(c.Request.Context(), doc); err != nil {
		c.String(http.StatusInternalServerError, "No se pudo guardar la conexión.")
		return
	}

	// Redirige de vuelta al frontend con un flag de éxito.
	redirect := strings.TrimRight(h.cfg.FrontendURL, "/") + "/explore?ml=connected"
	c.Redirect(http.StatusFound, redirect)
}

// MLStatus godoc — GET /api/integrations/ml/status
// Indica si el usuario ya conectó su cuenta de Mercado Libre.
func (h *IntegrationsHandler) MLStatus(c *gin.Context) {
	userID := c.GetString(middleware.KeyUserID)
	_, err := h.mlUserAccessToken(c.Request.Context(), userID)
	c.JSON(http.StatusOK, gin.H{"connected": err == nil})
}

// mlTokenResponse es la respuesta del endpoint de token de ML.
type mlTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	UserID       int64  `json:"user_id"`
}

func (h *IntegrationsHandler) mlExchangeToken(ctx context.Context, form url.Values) (*mlTokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.mercadolibre.com/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, io.ErrUnexpectedEOF
	}

	var out mlTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// mlUserAccessToken devuelve un access token válido del usuario, refrescándolo
// automáticamente si expiró. Retorna error si el usuario no ha conectado ML.
func (h *IntegrationsHandler) mlUserAccessToken(ctx context.Context, userID string) (string, error) {
	if userID == "" {
		return "", fmt.Errorf("usuario no identificado")
	}

	doc, err := h.loadMLToken(ctx, userID)
	if err != nil {
		return "", err
	}

	// Token aún válido
	if time.Now().Before(doc.ExpiresAt) {
		return doc.AccessToken, nil
	}

	// Refrescar usando el refresh_token
	if doc.RefreshToken == "" {
		return "", fmt.Errorf("sin refresh token")
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", h.cfg.MLClientID)
	form.Set("client_secret", h.cfg.MLClientSecret)
	form.Set("refresh_token", doc.RefreshToken)

	tok, err := h.mlExchangeToken(ctx, form)
	if err != nil {
		return "", err
	}

	updated := mlTokenDoc{
		UserID:       userID,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(tok.ExpiresIn-60) * time.Second),
		MLUserID:     doc.MLUserID,
		UpdatedAt:    time.Now(),
	}
	if err := h.saveMLToken(ctx, updated); err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}

func (h *IntegrationsHandler) loadMLToken(ctx context.Context, userID string) (*mlTokenDoc, error) {
	col := h.db.Collection(repository.ColMLTokens)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var doc mlTokenDoc
	if err := col.FindOne(ctx, bson.M{"userId": userID}).Decode(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func (h *IntegrationsHandler) saveMLToken(ctx context.Context, doc mlTokenDoc) error {
	col := h.db.Collection(repository.ColMLTokens)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	_, err := col.UpdateOne(ctx,
		bson.M{"userId": doc.UserID},
		bson.M{"$set": doc},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

// ─── OAuth: eBay client credentials ─────────────────────────────────────────────

func (h *IntegrationsHandler) ebayTokenFetch(ctx context.Context) (string, error) {
	h.mu.Lock()
	if h.ebayToken != "" && time.Now().Before(h.ebayTokenEx) {
		token := h.ebayToken
		h.mu.Unlock()
		return token, nil
	}
	h.mu.Unlock()

	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("scope", "https://api.ebay.com/oauth/api_scope")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.ebay.com/identity/v1/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(h.cfg.EbayClientID, h.cfg.EbayClientSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := h.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", io.ErrUnexpectedEOF
	}

	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}

	h.mu.Lock()
	h.ebayToken = out.AccessToken
	h.ebayTokenEx = time.Now().Add(time.Duration(out.ExpiresIn-60) * time.Second)
	h.mu.Unlock()
	return out.AccessToken, nil
}

// ─── Helpers HTTP ───────────────────────────────────────────────────────────────

func (h *IntegrationsHandler) get(ctx context.Context, endpoint string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "BabyApp/1.0 (+https://github.com)")
	req.Header.Set("Accept", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return nil, io.ErrUnexpectedEOF
	}
	return resp, nil
}

func (h *IntegrationsHandler) getJSON(ctx context.Context, endpoint string, out any) error {
	resp, err := h.get(ctx, endpoint)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

func (h *IntegrationsHandler) getJSONAuth(ctx context.Context, endpoint, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return io.ErrUnexpectedEOF
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// stripHTML elimina tags HTML básicos de los textos de las APIs.
func stripHTML(s string) string {
	for {
		start := strings.Index(s, "<")
		if start == -1 {
			break
		}
		end := strings.Index(s[start:], ">")
		if end == -1 {
			break
		}
		s = s[:start] + s[start+end+1:]
	}
	return strings.TrimSpace(s)
}
