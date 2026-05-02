# Offboarding MCP — Known Issues

## ~~convert_mailbox: EXO Unauthorized Error~~ (RESOLVED)
**Date**: 2026-03-30
**Step**: 4 — convert_mailbox
**Error**: `OperationStopped: UnAuthorized` when running Exchange Online PowerShell command
**Context**: Attempted to convert alice@example.com to shared mailbox.
**Root cause**: Two issues in `RunEXO` — (1) AccessToken passed as plain string, but EXO v3.2+ requires a `SecureString`; (2) `-Organization` was set to tenant ID (GUID) instead of tenant domain.
**Fix**: Wrapped token with `ConvertTo-SecureString` in `internal/graph/client.go`, added `organization` field to `msgraph_config.json` set to `example.com`.

## ~~backup_user_pc: Downloads folder not included by default~~ (RESOLVED)
**Date**: 2026-03-30
**Step**: 2 — backup_user_pc
**Issue**: Default folders were only Desktop and Documents.
**Fix**: Added Downloads to the default folder list in `internal/mcp/backup_tools.go`.

## ~~Wrong App Registration for Graph/EXO Auth~~ (RESOLVED)
**Date**: 2026-03-30
**Steps affected**: 4 (convert_mailbox), 5 (remove_m365_licenses)
**Error**: `403 Authorization_RequestDenied` on license removal and group management; `OperationStopped: UnAuthorized` on EXO commands via MCP tool (even though manual pwsh session works).
**Root cause**: `internal/graph/client.go` loads credentials from the shared `../configs/msgraph_config.json`, which uses the **InternalDashboard** app (`<INTERNAL_DASHBOARD_APP_ID>`). This app lacks the necessary permissions. The **offboarding-app** app (`<OFFBOARDING_APP_ID>`) has `Exchange.ManageAsApp`, Exchange Administrator role, `Group.ReadWrite.All`, and `Directory.ReadWrite.All` — it should be used instead.
**Fix**: Added `graph` section to `config.yaml` with offboarding-app app credentials. `graph.LoadConfig()` now accepts an optional `GraphOverride` — when provided, it takes priority over the shared `msgraph_config.json`. The shared config is unchanged.

## remove_m365_licenses: 403 on license revocation and group removal
**Date**: 2026-03-30
**Step**: 5 — remove_m365_licenses
**User**: alice@example.com
**Error**:
```
WARN: Remove from "": graph API error (403): Authorization_RequestDenied — "Insufficient privileges to complete the operation."
WARN: Could not check distribution lists: EXO command failed: exit status 1 — OperationStopped: UnAuthorized
FAIL: Revoke licenses: graph API error (403): Authorization_RequestDenied — "Insufficient privileges to complete the operation."
```
**Context**: Sign-in block succeeds, but group removal, distribution list check, and license revocation all fail with 403/Unauthorized. Two licenses remain: `O365_BUSINESS_ESSENTIALS`, `FLOW_FREE`. One group membership remains.
**Root cause**: Despite the earlier fix to use the offboarding-app app registration, the app still lacks `Directory.ReadWrite.All` or the permission grant has not taken effect. The EXO PowerShell session also fails to authenticate.
**Workaround**: Remove licenses and group membership manually via M365 Admin Center.
**Permanent fix needed**: Verify the offboarding-app app registration has `Directory.ReadWrite.All` (application permission, not delegated) with admin consent granted. Confirm EXO app-only auth is configured with a valid certificate or secret.
