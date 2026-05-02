# Employee Offboarding Playbook

## Quick Reference
| System | Tool/Access | Action |
|--------|------------|--------|
| ERP | `mcp__sql-prod__update_sql` | Set delete_flag='Y', active='N' |
| Active Directory | `mcp__ad__disable_user`, `mcp__ad__remove_user_from_group` | Disable, remove from groups |
| Microsoft 365 | `mcp__m365__convert_mailbox`, `mcp__m365__disable_user`, `mcp__m365__raw_graph`, `mcp__m365__raw_exo` | Convert mailbox, block sign-in, remove groups, revoke license |
| OneDrive Backup | Graph API + Python script | Download files to Synology via `offboarding_config.json` |
| ProntoForms | TrueContext admin portal (manual) | Deactivate user |
| Mosyle MDM | Mosyle admin portal (manual) | Unassign/wipe device |
| Atera | `mcp__atera__add_ticket_comment` | Document offboarding, close ticket |

---

## Checklist

```
EMPLOYEE OFFBOARDING CHECKLIST
==============================
Employee: _______________
Position: _______________
Location: _______________
Term Date: _______________
Requested by: _______________
Manager: _______________
Ticket #: _______________

PRE-CHECKS:
[ ] Confirm with manager — any email/OneDrive data to preserve?
[ ] Confirm with manager — any hardware to recover (laptop, dock, monitors, phone, keys, badge)?
[ ] If company phone assigned — check Mosyle for device, plan recovery/wipe
[ ] If driver — check ProntoForms account

ERP:
[ ] Check open orders (order_header.taker = '<USER_ID>')
[ ] Check open POs (purchase_order_hdr.created_by = '<USER_ID>')
[ ] Check if default buyer on any items (inv_mast.buyer_id = '<USER_ID>')
[ ] Check if default salesrep on any customers (customer.salesrep_id = '<USER_ID>')
[ ] Check for open transfers (transfer_hdr.created_by = '<USER_ID>')
[ ] Check for open quotes/projected orders — cancel stale, reassign active
[ ] Check for open RMAs — reassign
[ ] Clear taker password (frees it up for reuse)
    UPDATE users SET password = NULL WHERE id = '<USER_ID>'
[ ] Set delete_flag = 'Y' and active = 'N' on users table
    UPDATE users SET delete_flag = 'Y', active = 'N' WHERE id = '<USER_ID>'
    (Do NOT update until above checks are cleared)

ACTIVE DIRECTORY:
[ ] Disable AD account (mcp__ad__disable_user)
[ ] Set Description: "Disabled <DATE> - Offboarding Ticket #<NUM> - <Name>, <Dept>, <Location>"
    (Requires RSAT — run Set-ADUser <username> -Description "..." on an admin server)
[ ] Remove from all security groups (mcp__ad__remove_user_from_group)
[ ] Move to OU=Terminated,OU=Domain Users,DC=example,DC=local
    - This OU is configured to sync with Azure AD, so shared mailboxes remain intact
    - Safe for ALL disabled accounts, including those with shared mailboxes
    - Replaces the old "Disabled Users" OU approach which broke mailbox sync

MICROSOFT 365:
[ ] Convert mailbox to shared (mcp__m365__convert_mailbox)
    - MUST do this BEFORE moving AD account to Terminated OU
    - mcp__m365__convert_mailbox identity=<email> type=Shared
    - Verify: mcp__m365__raw_exo "Get-Mailbox -Identity <email> | Select RecipientTypeDetails"
    - Note: convert_mailbox may show old type due to caching — use raw_exo to verify
[ ] Grant the IT admin (admin@example.com) FullAccess on the shared mailbox
    - mcp__m365__add_mailbox_permission identity=<email> user=admin@example.com permission=FullAccess
[ ] Disable M365 account — block sign-in (mcp__m365__disable_user)
    - Sign-in block does NOT affect shared mailbox access or forwarding
[ ] Remove from all M365/distribution groups
    - GET users/<UPN>/memberOf to list groups
    - DELETE groups/<group_id>/members/<user_id>/$ref for M365/Teams groups
    - Distribution lists require EXO: Remove-DistributionGroupMember -Identity <group> -Member <email>
[ ] Revoke all licenses
    - POST users/<UPN>/assignLicense with removeLicenses:[<skuId>]
[ ] Set auto-reply if appropriate ("No longer with company, contact X")
[ ] Backup OneDrive to Synology (see Data Backup section below)
[ ] Remove from Teams (handled by group removal if Teams-connected)

MOBILE / MDM:
[ ] Check Mosyle — unassign device, remote wipe if not recovered
[ ] If company phone — recover device or confirm returned

PRONTOFORMS (if driver):
[ ] Check TrueContext for user account (mcp__truecontext__list_users)
[ ] Deactivate or remove user in TrueContext admin portal (manual)
[ ] Delivery scoreboard stops showing them automatically (no submissions)

NETWORK / REMOTE ACCESS:
[ ] Revoke VPN access (check Meraki Client VPN)

ATERA:
[ ] Update contact record with termination note
[ ] Remove agent association if dedicated machine

PERSONAL DATA POLICY:
[ ] Company email/OneDrive is company property
[ ] If ex-employee requests files or email access after termination,
    evaluate case by case with manager/HR input
[ ] Consider: nature of request, reason for termination, legal risk
[ ] Document any data provided and get manager/HR sign-off

HARDWARE RECOVERY:
[ ] Laptop returned?  [ ] YES [ ] NO [ ] N/A
[ ] Dock returned?    [ ] YES [ ] NO [ ] N/A
[ ] Monitor(s)?       [ ] YES [ ] NO [ ] N/A
[ ] Phone returned?   [ ] YES [ ] NO [ ] N/A
[ ] Keys/badge?       [ ] YES [ ] NO [ ] N/A
[ ] Other: _______________

VERIFICATION:
[ ] AD account shows disabled
[ ] M365 sign-in is blocked
[ ] M365 license count is 0
[ ] M365 group memberships removed
[ ] ERP user has delete_flag = 'Y' and active = 'N'
[ ] ProntoForms deactivated (if applicable)
[ ] Mosyle device unassigned (if applicable)

COMPLETION:
[ ] All steps verified
[ ] Ticket updated with offboarding notes
[ ] Ticket closed/resolved
[ ] Manager notified of completion
```

---

## ERP Pre-Check Queries

```sql
-- Open orders as taker (use 'completed' not 'complete')
SELECT order_no, taker, customer_id, order_date, completed FROM oe_hdr
WHERE taker = '<USER_ID>' AND completed = 'N' AND cancel_flag = 'N' AND delete_flag = 'N'

-- Open POs as creator
SELECT po_no, created_by FROM po_hdr WHERE created_by = '<USER_ID>' AND complete = 'N'

-- Default buyer on items
SELECT item_id, buyer_id FROM inv_mast WHERE buyer_id = '<USER_ID>'

-- Default salesrep on customers
SELECT customer_id, salesrep_id FROM customer WHERE salesrep_id = '<USER_ID>'

-- Open transfers
SELECT transfer_no, created_by, complete_flag FROM transfer_hdr WHERE created_by = '<USER_ID>' AND complete_flag = 'N'

-- Clear taker password (frees it up for reuse)
UPDATE users SET password = NULL WHERE id = '<USER_ID>'

-- Deactivate user (only after all above return 0 rows)
UPDATE users SET delete_flag = 'Y', active = 'N' WHERE id = '<USER_ID>'
```

## M365 Group Removal via Graph API

```
# List group memberships
GET users/<UPN>/memberOf

# Remove from each group
DELETE groups/<group_id>/members/<user_id>/$ref

# Revoke license
POST users/<UPN>/assignLicense
Body: {"addLicenses":[],"removeLicenses":["<skuId>"]}

# Common license SKU IDs:
# Business Basic: 3b555118-da6a-4418-894f-7df1e2096870
```

---

## Data Backup (Synology)

Config: `../configs/offboarding_config.json`
Target: `smb://offboard-svc@synology2/offboarding-archive`
Service account: `offboard-svc`

### Setup
Mount via Finder: Go > Connect to Server > `smb://offboard-svc@synology2/offboarding-archive`
(or `open smb://offboard-svc@synology2/offboarding-archive` from terminal)

### Folder Structure
For each user, create: `<username>_<term_date>/` containing:
- `onedrive/` — downloaded via Graph API (includes subfolders like Attachments, Teams Chat Files)
- `desktop/` — copied from workstation profile (C:\Users\<username>\Desktop) via SSH if machine available
- `documents/` — copied from workstation profile if needed
- `email/` — PST export if required (manual via EXO or Outlook)

```bash
# Create user folder
mkdir -p /Volumes/offboarding-archive/<username>_<YYYY-MM-DD>/{onedrive,desktop,documents}
```

### OneDrive Download via Graph API

The download process uses app credentials from `config_m365.yaml` to get an OAuth token,
then downloads each file via the `/drives/{driveId}/items/{itemId}/content` endpoint.

Steps:
1. Get the user's drive ID: `GET users/<email>/drive` → `id` field
2. List root files: `GET users/<email>/drive/root/children?$select=name,id,folder` → get item IDs
3. List folder contents: `GET drives/<driveId>/items/<folderId>/children` for each folder
4. Download each file: `GET drives/<driveId>/items/<itemId>/content` → binary file content

Note: The `@microsoft.graph.downloadUrl` from collection queries expires quickly.
Use the `/content` endpoint with a fresh OAuth token instead for reliable downloads.
The download script at `/tmp/download_all_onedrive.py` can be reused — update the user,
dest path, drive ID, and item list for each offboarding.

### Desktop/Profile Backup via SSH
If the user's workstation is available and has SSH enabled:
```bash
# Copy desktop files
scp -r administrator@<IP>:"C:/Users/<username>/Desktop/*" /Volumes/offboarding-archive/<username>_<date>/desktop/

# Copy documents
scp -r administrator@<IP>:"C:/Users/<username>/Documents/*" /Volumes/offboarding-archive/<username>_<date>/documents/
```

### ERP Considerations
- If user has open orders as taker, do NOT set delete_flag='Y' — leave the ERP account intact
  to preserve order references. The `taker` field is informational (who entered the order),
  not ownership — orders will still be fulfilled normally.
- Only set delete_flag='Y' when all pre-checks return 0 rows

---

## Completed Offboardings

| Employee | Position | Location | Date | Ticket | Notes |
|----------|----------|----------|------|--------|-------|
| Henry Hill | Delivery Driver | Branch D | 2026-03-20 | #214 | 2-day account, clean. ProntoForms needs manual deactivation. |
| Iris Ingram | Warehouse Associate | Branch E | 2026-03-20 | #222 | Termed 12/02/2025. Mailbox converted to shared, delegated to the IT admin. ERP clean. |
| Dan Dixon | Warehouse Associate | HQ | 2026-03-20 | #222 | Termed 03/16/2026. No mailbox. ERP clean. |
| Eve Edwards | Sales Associate | HQ | 2026-03-20 | #222 | Termed 02/27/2026. ERP NOT deleted — 61 open orders as taker. Mailbox converted to shared. |
| Frank Foster | Warehouse | HQ | 2026-03-20 | #222 | Termed 02/20/2026. Mostly already done. Removed last AD group. No mailbox, no ERP. |
| Jane Jenkins | — | — | 2026-03-20 | #222 | Termed 02/16/2026. No accounts found — AD, M365, ERP all empty. |
| Carol Carter | AP | HQ | 2026-03-20 | #222 | Termed 01/30/2026. Mailbox shared, forwarding to Grace. OneDrive backed up to Synology (48 files). PC at 10.0.10.149. |
| Kim Klein | — | — | 2026-03-20 | #222 | Termed 01/12/2026. Already fully offboarded. No AD, no M365, ERP already flagged. |
| Liam Lewis | — | — | 2026-03-20 | #222 | Termed 01/06/2026. No accounts found — AD, M365, ERP all empty. |
| Mark Marsh | — | — | 2026-03-20 | #222 | Termed 12/31/2025. No AD or M365. ERP flagged — clean. |
| Nora Norris | — | — | 2026-03-20 | #222 | Termed 12/30/2025. No accounts found — AD, M365, ERP all empty. |
| Olivia Ortiz | Sales Representative | Branch C | 2026-04-29 | #379 | Outside Sales. Mailbox converted to shared, FullAccess to the IT admin, auto-reply to Pete Patterson. M365 sign-in blocked, 2 licenses revoked. ERP NOT delete-flagged — 326 open orders as taker (taker password cleared, active=N already). OneDrive backed up (176 files / 250 MB) to Synology. Manager: Pete Patterson. Related ticket #380 for laptop reassignment to Pete. |
