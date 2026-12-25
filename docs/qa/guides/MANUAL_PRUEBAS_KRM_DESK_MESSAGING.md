# Manual de Pruebas — KRM Desk Messaging (`FEATURE-2026-12-23-182837`)

Guía práctica para probar todo lo implementado en **Navegador** y **Postman**: agentes aislados por tenant, inboxes cifrados, conversaciones/mensajes en cola, autorización de Reverb, presencia por sockets e interfaz Inertia + React.

---

## 1. Preparación del entorno local

### 1.1 Variables de entorno (`.env`)
Asegúrate de tener en tu `.env` las variables de Reverb y cola (puedes copiarlas de `.env.example`):

```env
BROADCAST_CONNECTION=reverb
REVERB_APP_ID=krm-desk
REVERB_APP_KEY=krm-desk-local-key
REVERB_APP_SECRET=krm-desk-local-secret
REVERB_HOST=localhost
REVERB_PORT=8080
REVERB_SCHEME=http

VITE_REVERB_APP_KEY=krm-desk-local-key
VITE_REVERB_HOST=localhost
VITE_REVERB_PORT=8080
VITE_REVERB_SCHEME=http

QUEUE_CONNECTION=redis
REDIS_QUEUE_CONNECTION=default
REDIS_QUEUE=default
```

> Nunca expongas `REVERB_APP_SECRET`, `APP_KEY` ni `APP_PREVIOUS_KEYS` con prefijo `VITE_`.

### 1.2 Migraciones y seeders
```bash
make migrate
make seed
make seed SEEDER=demo
```

Esto deja:
- Tenant **`KOIOSOFT`** con el usuario admin (`KRM_ADMIN_EMAIL`) y su fila `human` en `agents`.
- Tenant **`DEMO Tenant`** (slug `demo`) vinculado al mismo usuario admin para probar aislamiento con `TenantSwitcher`.

### 1.3 Levantar servicios (en terminales separadas)
```bash
# Terminal 1: Servidor web (o npm run dev para frontend HMR)
go run . serve

# Terminal 2: Worker de colas (necesario para outbound/inbound/offline jobs)
go run . queue:work

# Terminal 3: Servidor Reverb (necesario para WebSockets y presencia en vivo)
go run . reverb:start
```

---

## 2. Pruebas mediante el Navegador

### 2.1 Inicio de sesión y navegación
1. Abre `http://localhost:8000/login` e inicia sesión con `KRM_ADMIN_EMAIL`.
2. Verifica que la barra superior (`AppLayout`) muestra:
   - **Dashboard** (`/dashboard`)
   - **Inboxes** (`/inboxes`)
   - **Conversations** (`/conversations`)
   - **TenantSwitcher** con `KOIOSOFT` y `DEMO Tenant`.

### 2.2 Gestión de Inboxes (`/inboxes`)
1. **Crear inbox de email:**
   - Completa `name`, selecciona `channel: email`, `category: soporte` (o `general`), `from_address: soporte@koiosoft.com`, `from_name_template`, `reply_to_address`.
   - Opcional: ingresa un JSON válido en `config`, p. ej. `{"host":"smtp.example.com","port":587}`.
   - Envía el formulario.
   - **Esperado:** Redirección `303` a `/inboxes` y banner de **una sola vez** con `revealed_webhook_secret` (con botón copiar y cerrar).
   - Recarga la página (`F5`): el secreto en texto plano **ya no debe aparecer**; solo debe verse el badge `Secret configured` y la URL de solo lectura `/webhooks/{channel}/{tenant_uuid}/{inbox_uuid}`.
2. **Validación de canal/email (422):**
   - Intenta crear/editar un inbox `email` con `from_address: "no-es-correo"`.
   - **Esperado:** Error de validación inline bajo el campo.
3. **Editar sin sobrescribir `config`:**
   - Edita el inbox y cambia solo el `name` (dejando desmarcado *Replace encrypted channel configuration*).
   - **Esperado:** Se actualiza el nombre y el `encrypted_config` anterior se conserva intacto en BD.
4. **Activar / Desactivar:**
   - Pulsa `Deactivate` / `Activate` (`POST /inboxes/{uuid}/toggle`).
   - **Esperado:** Cambia el estado `is_active` y el filtro `?active=true` / `?active=false` refleja el cambio.
5. **Rotar secreto:**
   - Pulsa `Rotate secret` y confirma.
   - **Esperado:** Nuevo banner único `revealed_webhook_secret`; desaparece al recargar.
6. **Soft delete:**
   - Pulsa eliminar y confirma (`DELETE /inboxes/{uuid}`).
   - **Esperado:** Desaparece de `/inboxes`, pero sus conversaciones históricas siguen visibles en `/conversations`.

### 2.3 Conversaciones y mensajería (`/conversations`)
1. **Crear conversación manual:**
   - Selecciona un inbox **activo y no eliminado**, completa `contact.name` (y opcionalmente email/teléfono) y `subject`.
   - **Esperado:** Redirección `303` a `/conversations/{uuid}` con estado `open`.
   - Los inboxes inactivos o eliminados (`deleted_at != null`) no deben estar disponibles para crear nuevas conversaciones.
2. **Enviar respuesta outbound (`Reply`):**
   - En el composer, modo **Reply**, escribe un mensaje y envía.
   - **Esperado:** Se crea el mensaje como `pending`, se encola `SendOutgoingMessageJob` y al procesarlo `queue:work` pasa a `sent` (con driver stub seguro, sin envíos externos).
3. **Enviar nota interna (`Internal note`):**
   - Cambia a modo **Internal note**, escribe una nota y envía.
   - **Esperado:** Se guarda con estilo diferenciado (`internal_note`), estado `sent`, **no** se encola job de salida y se transmite solo al canal interno de la conversación.
4. **Cambiar estado:**
   - Usa los botones `Open` / `Resolved` / `Abandoned`.
   - **Esperado:** Actualiza el estado y emite evento `conversation.updated`.
5. **Simular mensaje entrante (solo `APP_ENV=local` o `testing`):**
   - En el panel de simulación de la conversación, envía un texto entrante.
   - **Esperado:** Se encola `ProcessIncomingMessageJob`, aparece el mensaje con `sender_type: contact`, se actualiza `last_message_at` y si estaba `abandoned` se reabre a `open`.
6. **Badges e indicadores:**
   - Verifica badges `Human` / `AI` en agentes asignados, remitentes e indicadores de typing.
   - Verifica en desktop (split-pane) y en vista móvil (lista ↔ hilo con botón *Back*).

### 2.4 Aislamiento multi-tenant y Realtime
1. Con `KOIOSOFT` activo, crea un inbox y una conversación.
2. Cambia a **`DEMO Tenant`** usando `TenantSwitcher`.
3. **Esperado:** No debes ver ni el inbox ni la conversación de `KOIOSOFT`.
4. Abre **2 pestañas** en la misma conversación:
   - Al escribir en una pestaña, la otra debe mostrar el indicador de *typing* (si Reverb está corriendo).
   - Al cerrar una pestaña con la otra abierta, el agente sigue `online`. Al cerrar la última pestaña, tras **30s** el job `CheckAgentOfflineJob` lo marca `offline`.

---

## 3. Pruebas mediante Postman

### 3.1 Configuración de cookies y CSRF (obligatorio para mutaciones)
Laravel for Go protege todas las rutas `POST`/`PUT`/`DELETE` del grupo `web` con CSRF.

1. En Postman, crea una colección con base URL `{{base_url}} = http://localhost:8000`.
2. Primero haz un **`GET {{base_url}}/login`** para que Postman guarde las cookies (`session` y `XSRF-TOKEN`).
3. En la pestaña **Headers** de cada petición mutadora (`POST`, `PUT`, `DELETE`), agrega:
   - `Accept: application/json`
   - `Content-Type: application/json`
   - `X-XSRF-TOKEN: {{xsrf_token}}` *(valor decodificado de la cookie `XSRF-TOKEN`)*
4. Inicia sesión con **`POST {{base_url}}/login`**:
   ```json
   {
     "email": "tu_admin@koiosoft.com",
     "password": "tu_password"
   }
   ```

> **Tip:** Si Postman redirige automáticamente en un `303`, desactiva *Automatically follow redirects* en **Settings** cuando quieras inspeccionar el código `303` y el header `Location`.

---

### 3.2 Endpoints de Inboxes

| Acción | Método y URL | Body JSON | Esperado |
|---|---|---|---|
| Listar | `GET /inboxes?active=true` | — | `200` (Inertia props con `X-Inertia: true`) |
| Crear | `POST /inboxes` | `{"name":"Soporte Email","channel":"email","category":"general","from_address":"soporte@koiosoft.com","config":{"host":"smtp.local"}}` | `303` → `/inboxes` + flash `revealed_webhook_secret` |
| Crear inválido | `POST /inboxes` | `{"name":"Mal","channel":"email","from_address":"invalido"}` | `422` |
| Editar (sin tocar config) | `PUT /inboxes/{{inbox_uuid}}` | `{"name":"Soporte Renombrado"}` | `303` → `/inboxes` |
| Toggle activo | `POST /inboxes/{{inbox_uuid}}/toggle` | `{}` | `303` → `/inboxes` |
| Rotar secreto | `POST /inboxes/{{inbox_uuid}}/rotate-secret` | `{}` | `303` → `/inboxes` + flash `revealed_webhook_secret` |
| Soft delete | `DELETE /inboxes/{{inbox_uuid}}` | — | `303` → `/inboxes` |

---

### 3.3 Endpoints de Conversaciones y Mensajes

| Acción | Método y URL | Body JSON | Esperado |
|---|---|---|---|
| Listar (con filtros) | `GET /conversations?status=open&category=general` | — | `200` (`selected_conversation: null`) |
| Ver detalle | `GET /conversations/{{conversation_uuid}}` | — | `200` (`selected_conversation` + `messages`) |
| Crear manual | `POST /conversations` | `{"inbox_uuid":"{{inbox_uuid}}","subject":"Consulta Postman","contact":{"name":"Juan Perez","email":"juan@example.com"}}` | `303` → `/conversations/{uuid}` |
| Enviar outbound | `POST /conversations/{{conversation_uuid}}/messages` | `{"direction":"outbound","body":"Hola desde Postman"}` | `201 Created` JSON (`delivery_status: "pending"`) |
| Enviar nota interna | `POST /conversations/{{conversation_uuid}}/messages` | `{"direction":"internal_note","body":"Nota solo interna"}` | `201 Created` JSON (`delivery_status: "sent"`) |
| Cambiar estado | `POST /conversations/{{conversation_uuid}}/status` | `{"status":"resolved"}` | `200` JSON (o `303` si no es JSON) |
| Estado inválido | `POST /conversations/{{conversation_uuid}}/status` | `{"status":"cerrado"}` | `422` |
| Typing | `POST /conversations/{{conversation_uuid}}/typing` | `{"is_typing":true}` | `204 No Content` |
| Simular inbound *(solo local/testing)* | `POST /conversations/{{conversation_uuid}}/simulate-inbound` | `{"body":"Mensaje entrante simulado"}` | `202 Accepted` JSON |

---

### 3.4 Endpoints de Presencia y Reverb

| Acción | Método y URL | Body JSON | Esperado |
|---|---|---|---|
| Heartbeat | `POST /presence/heartbeat` | `{"socket_id":"1234.5678"}` | `200` `{"availability":"online","last_active_at":"..."}` |
| Disconnect | `POST /presence/disconnect` | `{"socket_id":"1234.5678"}` | `200` `{"remaining_sockets":0,"offline_check_dispatched":true}` |
| Auth canal inboxes | `POST /broadcasting/auth` | `{"socket_id":"1234.5678","channel_name":"private-tenant.{{tenant_uuid}}.inboxes"}` | `200` con firma `auth` |
| Auth canal conversación | `POST /broadcasting/auth` | `{"socket_id":"1234.5678","channel_name":"private-tenant.{{tenant_uuid}}.conversation.{{conversation_uuid}}"}` | `200` con firma `auth` |

---

## 4. Checklist rápido de seguridad y aislamiento

- [ ] Intentar acceder a un `uuid` de otro tenant en `/inboxes/{uuid}`, `/conversations/{uuid}` o `/conversations/{uuid}/messages` devuelve **`404`**.
- [ ] Intentar enviar un mensaje o `/typing` con un usuario sin fila activa `human` en `agents` devuelve **`403`** en JSON.
- [ ] Intentar suscribirse en `/broadcasting/auth` a un canal de otro tenant o sin prefijo `private-` devuelve **`403`**.
- [ ] Ninguna respuesta JSON/Inertia/Reverb expone `id`, `tenant_id`, `agent_id`, `user_id`, `encrypted_config` ni `webhook_secret`.
- [ ] `POST /conversations/{uuid}/simulate-inbound` devuelve **`404`** cuando `APP_ENV=production` o `staging`.
