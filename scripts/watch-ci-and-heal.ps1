#!/usr/bin/env pwsh
<#
.SYNOPSIS
    Monitors GitHub Actions CI runs and triggers Antigravity with subagents to fix failures.
.DESCRIPTION
    1. Watches the current branch's latest CI run with `gh run watch`.
    2. If CI succeeds, exits cleanly (0).
    3. If CI fails, isolates failed job logs, strips noisy runner setup, and formats a triage packet.
    4. Invokes Antigravity (agy) to decompose tasks and spawn end-to-end specialist subagents
       (where each subagent reads, edits, and verifies its own domain fix).
.PARAMETER Interactive
    If specified, opens an interactive agy session instead of running in headless print mode.
.PARAMETER RunId
    Optional specific GitHub workflow run ID to triage instead of watching live.
#>
param(
    [switch]$Interactive = $false,
    [string]$RunId = ""
)

$ErrorActionPreference = "Stop"
$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoRoot = Split-Path -Parent $ScriptDir
Set-Location $RepoRoot

Write-Host "==========================================================" -ForegroundColor Cyan
Write-Host "       Studyloop Autonomous CI Auto-Healer (Factory)      " -ForegroundColor Cyan
Write-Host "==========================================================" -ForegroundColor Cyan

# 1. Resolve or Watch Workflow Run
if (-not $RunId) {
    # Check current git branch
    $currentBranch = (git branch --show-current).Trim()
    Write-Host "`n[1/4] Current branch is '$currentBranch'..." -ForegroundColor Cyan

    if ($currentBranch -eq "main") {
        Write-Host "Watching CI run for push to 'main'..." -ForegroundColor Yellow
        gh run watch --exit-status
        $watchExit = $LASTEXITCODE
    } else {
        # Check if an open PR exists for this branch
        $prInfo = gh pr view --json number,url,statusCheckRollup 2>&1 | Out-String
        if ($LASTEXITCODE -ne 0 -or $prInfo -match "no open pull requests") {
            Write-Host "[!] Note: CI only runs on PRs targeting 'main' or direct pushes to 'main'." -ForegroundColor Yellow
            Write-Host "    No open PR found for '$currentBranch'. Create a PR with 'gh pr create' to trigger CI." -ForegroundColor Yellow
            exit 0
        }

        Write-Host "Watching CI checks for Pull Request on '$currentBranch'..." -ForegroundColor Yellow
        gh pr checks --watch
        $watchExit = $LASTEXITCODE
    }

    if ($watchExit -eq 0) {
        Write-Host "`n[+] All CI checks passed cleanly! No remediation needed." -ForegroundColor Green
        exit 0
    }

    Write-Host "`n[-] CI run failed! Resolving run details..." -ForegroundColor Red
    $runInfo = gh run list --branch $currentBranch --limit 1 --json databaseId,workflowName,headBranch,url | ConvertFrom-Json
    if (-not $runInfo -or $runInfo.Count -eq 0) {
        # Fallback to general latest run
        $runInfo = gh run list --limit 1 --json databaseId,workflowName,headBranch,url | ConvertFrom-Json
    }
    if (-not $runInfo -or $runInfo.Count -eq 0) {
        Write-Error "Could not retrieve GitHub run info."
        exit 1
    }
    $targetRun = $runInfo[0]
    $RunId = $targetRun.databaseId
} else {
    Write-Host "`n[1/4] Triaging specified Run ID: $RunId" -ForegroundColor Yellow
}

# 2. Extract Failed Jobs & Logs
Write-Host "`n[2/4] Inspecting failed jobs for Run $RunId..." -ForegroundColor Yellow
$runData = gh run view $RunId --json jobs | ConvertFrom-Json
$failedJobs = $runData.jobs | Where-Object { $_.conclusion -eq "failure" }

if (-not $failedJobs -or $failedJobs.Count -eq 0) {
    Write-Host "[!] No failed jobs found in run $RunId. Exiting." -ForegroundColor Yellow
    exit 0
}

$artifactsDir = Join-Path $RepoRoot ".ci-remediation"
if (-not (Test-Path $artifactsDir)) {
    New-Item -ItemType Directory -Path $artifactsDir | Out-Null
}

$summaryFile = Join-Path $artifactsDir "failure-summary.md"
$summaryContent = @"
# CI Failure Triage Report
- **Run ID**: $RunId
- **Generated At**: $(Get-Date -Format "yyyy-MM-dd HH:mm:ss")
- **Failed Jobs Count**: $($failedJobs.Count)

## Failed Jobs Breakdown:
"@

foreach ($job in $failedJobs) {
    Write-Host " -> Extracting failed logs for job: $($job.name)..." -ForegroundColor DarkYellow
    $safeName = ($job.name -replace '[^a-zA-Z0-9_\-]', '_').ToLower()
    $jobLogFile = Join-Path $artifactsDir "$safeName.log"

    # Fetch failed logs for this specific job
    $rawLog = gh run view --job $job.databaseId --log-failed 2>&1 | Out-String

    # Filter out noisy CI runner preamble (apt, download progress, system setup)
    $filteredLines = $rawLog -split "`r?`n" | Where-Object {
        $_ -notmatch "Reading package lists" -and
        $_ -notmatch "Fetched [0-9]" -and
        $_ -notmatch "Selecting previously unselected" -and
        $_ -notmatch "Preparing to unpack" -and
        $_ -notmatch "Unpacking " -and
        $_ -notmatch "Setting up "
    }

    $filteredLines -join "`n" | Out-File -FilePath $jobLogFile -Encoding utf8

    $summaryContent += @"

### Job: $($job.name) (ID: $($job.databaseId))
- **Log File**: `.ci-remediation/$safeName.log`
- **Domain**: $(if ($job.name -like '*Backend*') { 'BACKEND (Go / SQLite / internal)' } elseif ($job.name -like '*Frontend*') { 'FRONTEND (Vue / Node / frontend)' } else { 'GENERAL / LINT' })
"@
}

$summaryContent | Out-File -FilePath $summaryFile -Encoding utf8
Write-Host "`n[3/4] Triage packet written to .ci-remediation/failure-summary.md" -ForegroundColor Green

# 3. Formulate Autonomous Dispatch Prompt
$prompt = @"
CRITICAL CI REMEDIATION TASK:
GitHub Actions CI failed on the current branch.
Review the triage report at: .ci-remediation/failure-summary.md and the job logs in .ci-remediation/

ORCHESTRATION INSTRUCTIONS (Coordinator Mode):
1. DECOMPOSE: Review the failed jobs. Decompose each distinct domain failure (e.g. backend Go tests vs frontend Vue tests) into separate, isolated tasks.
2. DISPATCH END-TO-END SPECIALIST SUBAGENTS:
   - For EACH isolated domain failure, invoke a dedicated subagent using 'invoke_subagent'.
   - The subagent must be an END-TO-END specialist: it reads the relevant log in .ci-remediation/, locates the source code, diagnoses the root cause, applies the fix to the files, and runs ONLY its domain-specific verification command.
   - RULE: Do NOT split reading and fixing into separate agents. The same subagent must diagnose, edit, and verify.
3. DOMAIN-SPECIFIC TESTING CONSTRAINTS (from AGENTS.md):
   - For Backend: Use 'go test -short ./internal/...' to verify. Do NOT touch frontend files or run npm.
   - For Frontend: Run 'npm run test' inside frontend/. Do NOT touch Go files.
   - Never use hardcoded fallbacks; adhere strictly to AGENTS.md invariants.
4. VERIFY: When all subagents finish, review 'git diff', confirm both tests pass, and report a clean summary.
"@

# 4. Trigger Antigravity
Write-Host "`n[4/4] Triggering Antigravity coordinator..." -ForegroundColor Cyan

if ($Interactive) {
    Write-Host "Opening interactive Antigravity session..." -ForegroundColor Green
    agy -i "$prompt"
} else {
    Write-Host "Running autonomous Antigravity execution..." -ForegroundColor Green
    agy -p "$prompt" --dangerously-skip-permissions --mode accept-edits
}
