@echo off
echo Building KRP Content Manager...
echo.

REM ─────────────────────────────────────────────────────────────────────────────
REM Supabase credentials (baked into the binary at compile time)
REM
REM Set these env vars before running build.bat, or edit the defaults below.
REM
REM   SUPABASE_URL      — your Supabase project URL, e.g. https://xxxx.supabase.co
REM   SUPABASE_ANON_KEY — your project's public anon key (safe to distribute)
REM
REM The anon key is intentionally public — Supabase Row Level Security is the
REM actual security boundary. NEVER put the service role key here.
REM ─────────────────────────────────────────────────────────────────────────────

REM Fall back to empty strings if env vars are not set (Supabase sync disabled)
if "%SUPABASE_URL%"==""      set SUPABASE_URL=
if "%SUPABASE_ANON_KEY%"=="" set SUPABASE_ANON_KEY=

if "%SUPABASE_URL%"=="" (
    echo [WARNING] SUPABASE_URL is not set. Supabase sync will be disabled in this build.
    echo           Set it with:  set SUPABASE_URL=https://xxxx.supabase.co
) else (
    echo Supabase URL:  %SUPABASE_URL%
)

if "%SUPABASE_ANON_KEY%"=="" (
    echo [WARNING] SUPABASE_ANON_KEY is not set. Supabase sync will be disabled in this build.
    echo           Set it with:  set SUPABASE_ANON_KEY=eyJhbGc...
) else (
    echo Supabase key:  %SUPABASE_ANON_KEY:~0,20%... (truncated for display)
)

echo.

go build ^
  -ldflags="-s -w -X krp-content-manager/internal/config.DefaultSupabaseURL=%SUPABASE_URL% -X krp-content-manager/internal/config.DefaultSupabaseAnonKey=%SUPABASE_ANON_KEY%" ^
  -o krp-content-manager.exe .

if %errorlevel% neq 0 (
    echo Build failed!
    pause
    exit /b 1
)

echo.
echo Build successful: krp-content-manager.exe
echo.
echo File size:
for %%A in (krp-content-manager.exe) do echo   %%~zA bytes (%%~A)
