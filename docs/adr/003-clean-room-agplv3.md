# ADR-003: Frontera Clean Room AGPLv3

- **Estado:** Aceptado / Vigente
- **Contexto:** El proyecto necesita evitar contaminación de licencia derivada de software o artefactos de referencia sujetos a AGPLv3.
- **Decisión:**
  - Todo el código de producción en `web-platform/` se implementa en sala limpia (*clean room*) a partir de especificaciones propias en `.sdd/` y documentación oficial de Laravel for Go.
  - Los directorios de referencia, ingeniería inversa, agentes o QA (`.reversa/`, `_reversa_sdd/`, `_reversa_docs/`, `.agents/`, `node_modules/`, `vendor/`, `docs/qa/`) quedan estrictamente excluidos del código fuente, del build y de la documentación de arquitectura.
- **Consecuencias:** KRM-Desk conserva libertad de licenciamiento comercial SaaS sobre su codebase Go + React/Inertia.
