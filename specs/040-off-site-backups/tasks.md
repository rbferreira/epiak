# Tasks: Off-site Backups

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: The target (#75)

- [x] T001 Migration 0021 `backup_offsite`; `offsite.Store` get, put with version, sealed secret (FR-001, FR-002)
- [x] T002 SigV4 signer checked against AWS's published test vector; S3 PUT, LIST, DELETE against an
  httptest server that verifies the signature (FR-003)
- [x] T003 SFTP with a required host key; a different key refused with both fingerprints (FR-004)
- [x] T004 Configuration export and import without the secret

## Phase 2: The copy (US1 to US3)

- [x] T005 `backup.Offsite` called after each automatic and manual backup; automatic copies pruned to
  `backup_keep` (FR-005)
- [x] T006 Failure recorded and logged, never returned; the backup signal raised with the off-site
  reason (FR-006)
- [x] T007 API: get, put, test; host key read without signing in (FR-001); tests in
  `internal/api/offsite_test.go`

## Phase 3: Screen and guide

- [x] T008 `Offsite.tsx` in Settings › Backups: kind, the fields of each, Test, host-key confirmation,
  last outcome (FR-007); `offsite.ts` with `offsite.test.ts`
- [x] T009 Texts in both catalogs, the audit label
- [x] T010 Guide (en, pt-BR) with an S3 example and the SFTP fingerprint steps; restore from the
  target (FR-008); backlog Done row
