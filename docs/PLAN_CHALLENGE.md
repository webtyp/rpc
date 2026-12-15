> Lee `AGENTS.md` en la raíz del repo antes de cualquier cambio.
> Termina por tu cuenta: cuando `gotest` pase y la documentación esté al día, haz commit, push y abre el PR sin preguntar. Si te bloqueas 30 minutos, abre el PR indicando qué falla.

# Plan: Exponer `Challenge` en `rpc.Error` desde `WWW-Authenticate` (D1, D7)

## Herramientas
```bash
go install webtyp.com/devflow/cmd/gotest@latest
export PATH="$PATH:$(go env GOPATH)/bin"
```

## Búsqueda en el ecosistema
- `grep -rn "HeaderWWWAuthenticate\|ChallengeMFARequired" ~/Dev/Project/webtyp/router ~/Dev/Project/webtyp/rpc`: `router.HeaderWWWAuthenticate` (`"WWW-Authenticate"`) y `router.ChallengeMFARequired` ya existen en `webtyp/router/headers.go:23-25`, pero `rpc/caller.go:204-214` y `rpc/errors.go:12-17` los ignoran al construir `*rpc.Error`.
- Decisión: **extender** `rpc.Error` con `Challenge string` leído de `resp.GetHeader(router.HeaderWWWAuthenticate)`.

## Puerta de diseño API (`api-design`)
1. **Arte previo:**
   - RFC 9470 §3 (`WWW-Authenticate` `insufficient_user_authentication`): <https://datatracker.ietf.org/doc/html/rfc9470#section-3>
   - GitHub Sudo Mode: <https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/sudo-mode>
   - Passkeys.dev WebAuthn: <https://www.passkeys.dev/docs/reference/webauthn/>
   El cliente HTTP lee `WWW-Authenticate` en respuestas 401 para distinguir falta de sesión de falta de segundo factor.
2. **Prueba del nombre para novatos:** `Error.Challenge string` (mismo sustantivo que `router.ChallengeMFARequired`).
3. **Libro de complejidad:**
   - Conceptos nuevos: +0 / −0
   - Archivos a tocar: +2 (`errors.go`, `caller.go`) / −0
   - Líneas en consumidor: +1 (`e.Challenge == router.ChallengeMFARequired`) / −0
   - Formas de hacer lo mismo: +0 / −0
4. **Dónde pertenece:** en `webtyp/rpc`, dueño del transporte del navegador (`api-harness` regla 11).
5. **Qué borra este cambio:** evita que las pantallas muestren `"rpc: 401 Unauthorized"` crudo o `0 / 0`.

## APIs usadas
- `router.HeaderWWWAuthenticate` (`webtyp/router/headers.go`)
- `fetch.Response.GetHeader(name string) string`

## Etapas

### Etapa 1 — Prueba TDD que falla hoy
Archivos: `tests/challenge_test.go`, `docs/TESTS.md`.
Escribir `TestCaller_CapturesWWWAuthenticateChallenge` simulando un 401 con cabecera `WWW-Authenticate: Bearer error="insufficient_user_authentication", error_description="multi-factor authentication required"` y verificando que `e, ok := err.(*rpc.Error)` tiene `e.Status == 401` y `e.Challenge == router.ChallengeMFARequired`.

### Etapa 2 — Capturar `Challenge` en `rpc.Error`
Archivos: `errors.go`, `caller.go`.
- En `errors.go`, agregar `Challenge string` a `type Error struct`.
- En `caller.go:205` (`answer`) y `caller.go:242` (`FetchFile`), poblar `Challenge: resp.GetHeader(router.HeaderWWWAuthenticate)`.

### Etapa 3 — Documentación
Actualizar `README.md`, `docs/ARCHITECTURE.md` y `docs/TESTS.md`.

## Verificación de entrega
- `gotest` en verde.
