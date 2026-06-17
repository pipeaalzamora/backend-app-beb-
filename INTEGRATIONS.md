# Integraciones externas — BabyApp

Todas las integraciones se consumen **a través del backend Go** (no directamente
desde el frontend ni la app móvil). Esto mantiene las API keys fuera del cliente,
centraliza el caché y evita problemas de CORS.

El frontend (Angular) y la app móvil (Flutter) consumen los endpoints
`/api/integrations/*` del backend con su token de Firebase, igual que el resto
de la API.

## Resumen de fuentes

| # | Fuente | Uso | ¿Requiere key? | Endpoint backend |
|---|--------|-----|----------------|------------------|
| 1 | Mercado Libre Chile | Productos reales en CLP (juguetes, cunas, ropa, mamaderas) | Sí (client_id + secret) | `GET /api/integrations/products?source=mercadolibre` |
| 2 | MedlinePlus (español) | Consejos de salud, fiebre, sueño, alimentación | **No** | `GET /api/integrations/health-topics` |
| 3 | CPSC Recalls | Alertas de productos peligrosos/retirados | **No** | `GET /api/integrations/recalls` |
| 4 | GNews | Noticias en español filtradas por Chile | Sí (token) | `GET /api/integrations/news` |
| 5 | Walmart Chile | Catálogo Walmart (opcional) | Sí (api key) | `GET /api/integrations/products?source=walmart` |
| 6 | eBay Browse | Comparación global (fallback) | Sí (client_id + secret) | `GET /api/integrations/products?source=ebay` |

---

## 1. Mercado Libre Chile (principal)

Productos reales en Chile con precios en CLP y vendedores locales (sitio `MLC`).

Mercado Libre exige **OAuth de usuario** (Authorization Code flow) para buscar
productos. El backend implementa el flujo completo: el usuario conecta su cuenta
una sola vez, y el backend guarda y refresca los tokens automáticamente.

### Cómo configurarlo tú (una vez)

1. Entra a https://developers.mercadolibre.cl con tu cuenta de Mercado Libre.
2. **Mis aplicaciones → Crear aplicación**.
3. En **Redirect URI** pon EXACTAMENTE la URL de callback del backend:
   - Local: `http://localhost:8888/api/integrations/ml/callback`
   - Producción: `https://baby-backend-cz56.onrender.com/api/integrations/ml/callback`
   - (Puedes agregar ambas URIs en la app de ML.)
4. En **Scopes** marca al menos `read`.
5. Copia el **App ID (Client ID)** y el **Client Secret**.

**En el `.env` (y en Render → Environment):**
```
ML_CLIENT_ID=tu_app_id
ML_CLIENT_SECRET=tu_client_secret
ML_REDIRECT_URI=https://baby-backend-cz56.onrender.com/api/integrations/ml/callback
```

> ⚠️ La `ML_REDIRECT_URI` del `.env` debe ser **idéntica** a la registrada en la
> app de Mercado Libre, o ML rechazará el callback.

### Cómo funciona para el usuario final

1. El usuario entra a la pestaña "Productos" en la app.
2. Si no ha conectado ML, ve un botón **"Conectar Mercado Libre"**.
3. Al pulsarlo, se le redirige a Mercado Libre para autorizar (login + permiso).
4. ML lo devuelve al backend (`/ml/callback`), que guarda los tokens.
5. El backend redirige de vuelta a la app (`/explore?ml=connected`) y ya puede
   buscar productos. El token se refresca solo; no hay que reconectar.

### Flujo OAuth (técnico)

```
Usuario → GET /api/integrations/ml/connect   → { authUrl }
Usuario → (browser) authUrl en Mercado Libre → autoriza
ML      → GET /api/integrations/ml/callback?code=...&state=userID
backend → intercambia code por access_token + refresh_token (los guarda en Mongo)
backend → redirect a FRONTEND_URL/explore?ml=connected
```

Endpoints:
- `GET /api/integrations/ml/connect` → `{ authUrl }` (requiere auth Firebase)
- `GET /api/integrations/ml/status` → `{ connected: bool }`
- `GET /api/integrations/ml/callback` → callback de ML (sin auth Firebase; el
  userID viaja en `state`)

Los tokens se guardan en la colección `ml_tokens`, uno por usuario, con su
`refresh_token`. El backend refresca automáticamente antes de cada búsqueda.

---

## 2. MedlinePlus en español (sin key)

Servicio web gratuito de la Biblioteca Nacional de Medicina de EE.UU. Devuelve
contenido de salud en español. **No requiere registro ni API key.**

Endpoint usado: `https://wsearch.nlm.nih.gov/ws/query?db=healthTopicsSpanish`

No hay nada que configurar.

---

## 3. CPSC Recalls (sin key)

Alertas de productos retirados del mercado (juguetes, coches, cunas, sillas).
**No requiere API key.**

El backend ahora:
- **Filtra solo productos de bebé/maternidad** (cunas, coches, juguetes, etc.)
- **Traduce los peligros al español** ("Choking" → "Riesgo de asfixia", etc.)
- Formatea las fechas a `DD-MM-AAAA`

El título y descripción detallada pueden seguir en inglés (la fuente es de
EE.UU.); los peligros principales sí están en español.

---

## 4. Noticias (GNews + BioBío)

Noticias en español **filtradas siempre por maternidad, crianza y bebés**.

El backend combina dos fuentes:
- **GNews** (`lang=es&country=cl`) — requiere key, ver abajo
- **BioBío Chile** (RSS) — sin key, medio chileno

Ambas se filtran por palabras clave de maternidad (bebé, lactancia, embarazo,
crianza, pediatría, etc.) y se deduplican por URL.

**Cómo obtener la key de GNews:**
1. Regístrate gratis en https://gnews.io/register
2. Copia el **API token** de tu dashboard.
3. Plan gratuito: ~100 requests/día.

**En el `.env`:**
```
GNEWS_API_KEY=tu_token
```

Si no configuras GNews, las noticias seguirán funcionando solo con BioBío.

---

## 5. Walmart Chile Marketplace (opcional)

Requiere onboarding como **seller** de Walmart Chile. El punto de integración
está listo en el backend, pero mientras no tengas credenciales de seller el
endpoint responde vacío.

**En el `.env`:**
```
WALMART_API_KEY=tu_api_key
```

---

## 6. eBay Browse API (opcional / fallback)

Catálogo global. **No es Chile-first** y puede no tener envío a Chile. Útil solo
para comparar productos globales.

**Cómo obtener las credenciales:**
1. Regístrate en https://developer.ebay.com
2. Crea un keyset de **Production**.
3. Copia el **App ID (Client ID)** y el **Cert ID (Client Secret)**.

**En el `.env`:**
```
EBAY_CLIENT_ID=tu_client_id
EBAY_CLIENT_SECRET=tu_cert_id
```

El backend gestiona el token OAuth (`client_credentials`) automáticamente.

---

## Comportamiento sin keys

Las fuentes que requieren key (Mercado Libre, GNews, Walmart, eBay) responden
**HTTP 503** con un mensaje claro si la key no está configurada. El frontend y
la app móvil muestran un aviso amistoso ("Fuente no configurada") en lugar de
un error.

MedlinePlus y CPSC funcionan siempre, sin configuración.

---

## Atribución y cumplimiento

Cada respuesta incluye un objeto `source` con `name`, `url` y `disclaimer`.
El frontend muestra esta atribución al pie de los resultados. **No elimines esta
atribución** — es requisito de licencia de varias de estas fuentes (MedlinePlus,
datos públicos, etc.).

---

## Endpoints disponibles

Todos requieren autenticación (token Firebase en `Authorization: Bearer`).

```
GET /api/integrations/products?q=cuna&source=mercadolibre&limit=20
GET /api/integrations/health-topics?q=fiebre&limit=10
GET /api/integrations/recalls?q=stroller&limit=20
GET /api/integrations/news?q=lactancia&limit=10
```

Parámetro `source` para productos: `mercadolibre` (default) | `walmart` | `ebay`.
