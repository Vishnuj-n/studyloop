# Cloud Dashboard & Cloud Server Developer Handover Guide

Welcome! This guide is designed to help a developer take over, configure, debug, and enhance the **AI Tutor Cloud Dashboard** (`cloud-dashboard/`) and **Go Cloud Server** (`cmd/cloud-server/`).

---

## 1. System Architecture Overview

The Wails desktop client syncs classroom progress through the configured endpoint. The Vue teacher dashboard calls the Go cloud server for authentication and uses its classroom session token for protected requests. The dashboard also accesses Supabase REST and the assignment storage bucket with a public key and classroom session. [API contracts](DATA_API.md)

## 2. Setting Up Backend Access

For an existing Supabase project, grant each maintainer the project role their work requires. For an isolated development project, apply the schema and storage SQL in [cloud-dashboard/supabase](../cloud-dashboard/supabase) in filename order for the numbered scripts.

- Dashboard and desktop configuration use the Supabase project URL and public anon or publishable key. The key is visible to clients and database access is governed by row-level security.
- Set `SUPABASE_SERVICE_ROLE_KEY` in the private environment of `cmd/cloud-server`. It bypasses row-level security. Only trusted operators deploying or running that server need this key. Keep it out of dashboard `VITE_*` settings, desktop builds, and source control. [Supabase API keys](https://supabase.com/docs/guides/getting-started/api-keys)

## 3. Environment Variables Configuration

Copy the example environment files to create local `.env` files:

### Cloud Dashboard (`cloud-dashboard/.env`)
```bash
cp cloud-dashboard/.env.example cloud-dashboard/.env
```
Update `cloud-dashboard/.env`:
```env
VITE_SUPABASE_URL=https://<your-project-ref>.supabase.co
VITE_SUPABASE_ANON_KEY=<your-anon-key>
VITE_CLASSROOM_CODE=BIO101
VITE_API_URL=http://localhost:8080
```

### Go Cloud Server (`cmd/cloud-server/.env`)
```bash
cp cmd/cloud-server/.env.example cmd/cloud-server/.env
```
Update `cmd/cloud-server/.env`:
```env
SUPABASE_URL=https://<your-project-ref>.supabase.co
SUPABASE_SERVICE_ROLE_KEY=<your-service-role-key>
PORT=8080
CORS_ALLOWED_ORIGINS=http://localhost:5173
```

---

## 4. Running & Debugging the Components

### A. Running the Cloud Server (`cmd/cloud-server`)
```bash
# From project root:
go run ./cmd/cloud-server
```
Health Check:
```bash
curl http://localhost:8080/health
```

### B. Running the Cloud Dashboard (`cloud-dashboard`)
```bash
cd cloud-dashboard
npm install
npm run dev
```
Open `http://localhost:5173` in your browser.

---

## 5. Developer Takeover Checklist & Issue Roadmap

Here is the current status and roadmap of tasks for fixing and upgrading the Cloud Dashboard & Server:

### 1. Verification of Auth & CORS Flow
- **Goal:** Ensure cross-origin requests from `localhost:5173` to `localhost:8080` pass `x-session-token` headers correctly.
- **Verification:** Login via Cloud Dashboard web app and check browser network console for CORS preflight (`OPTIONS`) handling.

### 2. Assignment PDF Storage Bucket Uploads
- **Goal:** Teachers can upload PDFs to the Supabase Storage bucket `assignments`.
- **Key Code:** [`cloud-dashboard/src/composables/useDashboard.js`](../cloud-dashboard/src/composables/useDashboard.js)
- **Check:** Verify RLS policy on bucket `assignments` allows inserts using session tokens.

### 3. Student Socratic Red Alert Filter
- **Goal:** Highlighting students who are stuck in consecutive quiz failure loops (`external_help_required = true`).
- **Check:** Verify that `student_notebooks` rows update `external_help_required = true` after the classroom sync endpoint processes the notebook update.

---

## 6. Building for Production

When bundling the Desktop client for distribution:
```bash
# Pass environment variables for production sync endpoints:
$env:CLOUD_SYNC_URL = "https://<your-cloud-server>/api/sync"
$env:SUPABASE_ANON_KEY = "<your-anon-key>"

python scripts/build.py
```
