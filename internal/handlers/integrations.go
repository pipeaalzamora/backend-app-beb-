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

	"github.com/gin-gonic/gin"
)

// IntegrationsHandler agrupa las integraciones Chile-first:
// productos (Mercado Libre / Walmart / eBay), salud (MedlinePlus),
// seguridad (CPSC recalls) y noticias (GNews).
//
// Todas las llamadas se hacen desde el backend para mantener las API keys
// fuera del frontend/móvil y centralizar caché + manejo de errores.
type IntegrationsHandler struct {
	cfg    *config.Config
	client *http.Client

	mu          sync.Mutex
	mlToken     string
	mlTokenExp  time.Time
	ebayToken   string
	ebayTokenEx time.Time
}

// NewIntegrationsHandler crea el handler con la config cargada.
func NewIntegrationsHandler(cfg *config.Config) *IntegrationsHandler {
	return &IntegrationsHandler{
		cfg:    cfg,
		client: &http.Client{Timeout: 20 * time.Second},
	}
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

	token, err := h.mercadoLibreToken(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "no se pudo autenticar con Mercado Libre"})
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

// Recalls godoc — GET /api/integrations/recalls?q=stroller&limit=20
func (h *IntegrationsHandler) Recalls(c *gin.Context) {
	limit := parseLimit(c.Query("limit"))
	query := strings.TrimSpace(c.Query("q"))

	endpoint := "https://www.saferproducts.gov/RestWebServices/Recall?format=json"
	if query != "" {
		endpoint += "&RecallTitle=" + url.QueryEscape(query)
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
		hazards := make([]string, 0, len(r.Hazards))
		for _, hz := range r.Hazards {
			hazards = append(hazards, hz.Name)
		}
		recalls = append(recalls, Recall{
			ID:          r.RecallNumber,
			Title:       r.Title,
			Date:        r.RecallDate,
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
			Disclaimer: "Alertas de EE.UU.; muchas marcas llegan a Chile vía importación.",
		},
		Count: len(recalls),
		Items: recalls,
	})
}

// ─── Noticias: GNews (requiere key) ────────────────────────────────────────────

// News godoc — GET /api/integrations/news?q=lactancia&limit=10
func (h *IntegrationsHandler) News(c *gin.Context) {
	if h.cfg.GNewsAPIKey == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "GNews no está configurado. Define GNEWS_API_KEY en el .env",
		})
		return
	}

	query := strings.TrimSpace(c.DefaultQuery("q", "bebé crianza"))
	limit := parseLimit(c.Query("limit"))
	if limit > 25 {
		limit = 25 // límite de GNews en plan free
	}

	endpoint := fmt.Sprintf(
		"https://gnews.io/api/v4/search?q=%s&lang=es&country=cl&max=%d&token=%s",
		url.QueryEscape(query), limit, url.QueryEscape(h.cfg.GNewsAPIKey))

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

	if err := h.getJSON(c.Request.Context(), endpoint, &raw); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "no se pudo consultar GNews"})
		return
	}

	articles := make([]NewsArticle, 0, len(raw.Articles))
	for _, a := range raw.Articles {
		articles = append(articles, NewsArticle{
			Title:       a.Title,
			Description: a.Description,
			URL:         a.URL,
			Image:       a.Image,
			Source:      a.Source.Name,
			PublishedAt: a.PublishedAt,
		})
	}

	c.JSON(http.StatusOK, listResponse{
		Source: SourceInfo{
			Name:      "GNews (es / Chile)",
			URL:       "https://gnews.io",
			FetchedAt: time.Now(),
		},
		Count: len(articles),
		Items: articles,
	})
}

// ─── OAuth: Mercado Libre client credentials ───────────────────────────────────

func (h *IntegrationsHandler) mercadoLibreToken(ctx context.Context) (string, error) {
	h.mu.Lock()
	if h.mlToken != "" && time.Now().Before(h.mlTokenExp) {
		token := h.mlToken
		h.mu.Unlock()
		return token, nil
	}
	h.mu.Unlock()

	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", h.cfg.MLClientID)
	form.Set("client_secret", h.cfg.MLClientSecret)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.mercadolibre.com/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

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
	h.mlToken = out.AccessToken
	// renovar 60s antes de expirar
	h.mlTokenExp = time.Now().Add(time.Duration(out.ExpiresIn-60) * time.Second)
	h.mu.Unlock()
	return out.AccessToken, nil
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
