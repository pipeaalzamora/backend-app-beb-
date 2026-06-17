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

> ⚠️ **Importante (cambio de política de Mercado Libre):** desde 2024/2025
> Mercado Libre **restringió el endpoint público de búsqueda** (`/sites/MLC/search`)
> para apps que usan solo `client_credentials`. Ahora exige el **Authorization
> Code flow** (el usuario debe autorizar la app). Con solo client_id/secret el
> token se obtiene, pero la búsqueda devuelve `403 forbidden`.
>
> El backend ya detecta esto y responde **503** con un mensaje claro; el frontend
> muestra "Fuente no configurada / requiere autorización". Para habilitar la
> búsqueda completa hay que implementar el flujo OAuth con redirect (pendiente,
> ver sección "Pendiente: OAuth de usuario ML" más abajo).

**Cómo obtener las credenciales:**
1. Entra a https://developers.mercadolibre.cl con tu cuenta de Mercado Libre.
2. Ve a **Mis aplicaciones → Crear aplicación**.
3. Completa el formulario. En "Redirect URI" puedes poner `https://localhost`
   (no se usa para el flujo `client_credentials` que usamos aquí).
4. Copia el **App ID (Client ID)** y el **Client Secret**.

**En el `.env`:**
```
ML_CLIENT_ID=tu_app_id
ML_CLIENT_SECRET=tu_client_secret
```

### Pendiente: OAuth de usuario ML
Para búsquedas completas se necesita: redirigir al usuario a
`https://auth.mercadolibre.cl/authorization?response_type=code&client_id=...&redirect_uri=...`,
recibir el `code`, intercambiarlo por un `access_token` de usuario, y guardarlo.
Es un trabajo adicional que se puede agregar cuando lo necesites.

---

## 2. MedlinePlus en español (sin key)

Servicio web gratuito de la Biblioteca Nacional de Medicina de EE.UU. Devuelve
contenido de salud en español. **No requiere registro ni API key.**

Endpoint usado: `https://wsearch.nlm.nih.gov/ws/query?db=healthTopicsSpanish`

No hay nada que configurar.

---

## 3. CPSC Recalls (sin key)

Alertas de productos retirados del mercado en EE.UU. (juguetes, coches, cunas,
sillas). Aunque es de EE.UU., muchas marcas llegan a Chile vía importación.
**No requiere API key.**

Endpoint usado: `https://www.saferproducts.gov/RestWebServices/Recall?format=json`

No hay nada que configurar.

---

## 4. GNews (noticias)

Noticias y artículos en español, filtrados por Chile (`lang=es&country=cl`).

**Cómo obtener la key:**
1. Regístrate gratis en https://gnews.io/register
2. En tu dashboard, copia el **API token**.
3. Plan gratuito: ~100 requests/día (suficiente para uso personal).

**En el `.env`:**
```
GNEWS_API_KEY=tu_token
```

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
