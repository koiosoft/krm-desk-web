---
description: Bootstrap requirements for a new project — goal, target platform, stack constraints, user preferences, and mandatory tooling. Consumed by sdd-plan-bootstrap to produce .sdd/plans/BOOTSTRAP.md.
category: SDD
---
# REQUERIMIENTO SDD: BOOTSTRAP — CAPA 0 (KRM-DESK)

## 1. Objetivo
Acondicionar el repositorio base recién instalado de **Laravel Go** para iniciar el Sprint 1 de **KRM-Desk**, dejando operativa la infraestructura local de datos (PostgreSQL 16 con soporte real de RLS + Redis 7), el empaquetado de producción en Docker y la base de frontend en React + TypeScript + Tailwind + shadcn/ui.

## 2. Restricciones No Negociables
- **Respetar la raíz nativa de Laravel Go:** NO mover la aplicación a subcarpetas (`/app` o similares). Mantener intactos `.agents/`, `AGENTS.md`, `CLAUDE.md`, `go.mod`, `package.json` y el árbol nativo del framework.
- **Desarrollo Híbrido:** PostgreSQL 16 y Redis 7 corren en Docker (`compose.yaml`). Laravel Go y Vite corren nativos en el host para máxima velocidad con agentes.
- **Docker de Producción único:** Un solo `docker/Dockerfile` multi-stage para producción (y validación local de build). No crear contenedores separados para Stage.
- **RLS real desde el Día 1:** La aplicación NO puede conectarse a PostgreSQL como superusuario (`postgres`), ya que el superusuario ignora las políticas Row-Level Security (RLS).

---

## 3. Alcance del Bootstrap (Entregables)

### 3.1. Infraestructura de Datos en Docker (Desarrollo Local)
1. Crear `compose.yaml` en la raíz con únicamente dos servicios:
   - **`postgres`** (`postgres:16-alpine`): puerto `5432`, volumen persistente, healthcheck (`pg_isready`) y montaje de `./docker/postgres/init.sql` en `/docker-entrypoint-initdb.d/`.
   - **`redis`** (`redis:7-alpine`): puerto `6379`, volumen persistente y healthcheck (`redis-cli ping`).
2. Crear `docker/postgres/init.sql` que:
   - Habilite las extensiones `pgcrypto` y `uuid-ossp`.
   - Cree el rol de aplicación **`krm_app`** con `NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS`.
   - Otorgue permisos de uso y DML sobre el esquema `public` (incluyendo `ALTER DEFAULT PRIVILEGES` para futuras migraciones).

### 3.2. Empaquetado de Producción (Docker Multi-Stage)
1. Crear `docker/Dockerfile` con 3 etapas:
   - **`frontend-builder` (Node):** instala dependencias y compila los assets de React/Tailwind/Vite (`npm run build`).
   - **`backend-builder` (Golang):** compila el binario estático Linux de Laravel Go (`CGO_ENABLED=0 GOOS=linux`).
   - **`runtime` (Alpine con `ca-certificates` y `tzdata`):** copia únicamente el binario compilado, los assets estáticos generados y la estructura mínima de `storage/` con usuario no-root.
2. Crear `.dockerignore` excluyendo `node_modules`, `.git`, `storage/logs/*`, `.env` y archivos temporales.

### 3.3. Configuración de Entorno y Base Frontend
1. Configurar `.env.example` (y `.env` local) con:
   - Conexión a PostgreSQL usando el rol `krm_app` (y variable separada opcional para migraciones si el framework requiere dueño de esquema).
   - Conexión a Redis (`localhost:6379`) para sesiones, caché y colas.
   - Variables base para Reverb WebSockets y clave de cifrado de aplicación.
2. Verificar que la base frontend instalada (React + TypeScript + Tailwind CSS + Inertia) compile sin errores e inicializar **shadcn/ui** con variables CSS listas para White-Label (`--primary`, `--accent`, etc.).
3. Crear un `Makefile` mínimo en la raíz con atajos estándar: `make infra-up`, `make infra-down`, `make test`, `make docker-build`.

---

## 4. Criterios de Aceptación (Definition of Done)
El Bootstrap se considera **COMPLETADO** únicamente si se cumplen todas estas verificaciones:

1. **Infraestructura:** `docker compose up -d` levanta `postgres` y `redis` en estado `healthy`.
2. **Validación RLS:** Una consulta sobre `pg_roles` para el usuario configurado en `.env` (`krm_app`) confirma `rolsuper = false` y `rolbypassrls = false`.
3. **Aplicación Nativa:** Laravel Go conecta a PostgreSQL y Redis, ejecuta las migraciones base sin errores y responde correctamente en la ruta de bienvenida (`/`).
4. **Frontend:** Vite compila React + TypeScript + Tailwind + shadcn/ui sin errores ni warnings críticos.
5. **Pruebas Base:** La suite inicial (`go test ./...`) pasa en verde.
6. **Smoke Test Producción:** `docker build -f docker/Dockerfile -t krm-desk:bootstrap .` finaliza con código de salida `0`.

## 5. Fuera de Alcance (NO implementar en Bootstrap)
- Tablas de dominio de KRM-Desk (`tenants`, `inboxes`, `conversations`, `messages`) → corresponden a las tareas del Sprint 1.
- Lógica de autenticación multi-tenant, políticas RLS específicas de tablas o canales Reverb de negocio.
- Integraciones externas (WhatsApp, OpenRouter/JEV, Meta, MercadoLibre).