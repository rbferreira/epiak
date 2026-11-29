# Tasks: Install

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Packaging

- [x] T001 `Dockerfile`, `.dockerignore`, `docker-compose.yaml`, `.env.example` (FR-001, FR-002)
- [x] T002 `--agents-dir` / `EPIAK_AGENTS_DIR` in `cmd/epiak` with a test (FR-003)

## Phase 2: Docs

- [x] T003 `docs/guide/install.md`: scenarios, building from source, first login, agents,
  upgrading (FR-004, FR-007)
- [x] T004 `docs/guide/pt-BR/install.md`: the same content (FR-004)
- [x] T005 `README.md`: Install section (FR-005)
- [x] T006 `INSTALL-WITH-AI.md` (FR-006)

## Phase 3: Verify

- [x] T007 `docker compose up -d --build` with Docker 29 (2026-11-14, on a homelab CT with Docker; the lab CT
  cannot run containers): image 28 MB, runs as uid 65532; the passwords from `.env`, admin/admin
  refused; both agents served with matching checksums and the install script; a ping check of the
  gateway up; data kept across a restart; no warning or error in the log
- [ ] T008 Coolify recipe run once on the maintainer's Coolify, and corrected if it differs
