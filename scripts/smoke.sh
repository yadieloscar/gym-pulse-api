#!/usr/bin/env bash
# scripts/smoke.sh — 5-second contract smoke test for the local API.
#
# What it asserts:
#   1. /health is 200
#   2. PUT /api/v1/settings atomically applies partial changes and preserves
#      omitted values
#   3. PUT /api/v1/settings accepts weekly_goal=1 (regression for the bug
#      where validator required min=3 and broke onboarding)
#   4. GET /api/v1/stats/distribution returns either an array or `null`
#   5. legacy adoption, exact goal-mutation replay, and bounded date ranges
#   6. goal profile → starter copy → dated scheduled workout → required and
#      extra sets → incomplete outcome → participation remains separate
#   7. notes-only and overrides-only day-log edits preserve performed sets
#   8. sport creation is idempotent and records participation for the date
#   9. an imported health workout is created once; re-import answers 200
#  10. a finished workout's health export is recorded once (201, 200, 409)
#  11. a sport unit schedules a session completed once by a linked activity
#  12. a wrong link is repaired by unlink and link-existing (contract 1.3.0)
#  13. nutrition target and days: save, replay, conflicts, Health precedence, clear, ranges
#  14. mobility sessions replay, conflict, delete, and never move stats or participation (contract 1.4.0)
#  18. an off-plan log stores an exercise added during the workout, and every response
#      names the contract version (contract 1.30.0)
#  17. a log takes an Apple Health session, stands for its import, and is deleted (contract 1.26.0)
#  16. a second user gets 404 or a refusal on the first user's resources, which stay
#      unchanged (needs OTHER_USER_ID seeded in auth.users)
#  19. prep drafts are built by the engine, sized to the target, and accepted as meals with
#      batches in one step (contract 1.32.0)
#  15. knee kit days: create, replay, conflicts, full replacement, range, export, and never move
#      stats or participation (contract 1.7.0)
#
# Requirements:
#   - API container running on :8080 (see README local development instructions)
#   - SUPABASE_JWKS_URL **must be unset** in the container, or this script
#     can't authenticate with an HMAC test JWT. Temporary override:
#
#       docker compose stop api
#       SUPABASE_JWKS_URL='' docker compose up -d api   # re-creates without JWKS
#
#     Then re-enable JWKS the same way after smoke tests pass.
#
# Usage:
#   ./scripts/smoke.sh                # uses default localhost:8080
#   API=http://localhost:8080 ./scripts/smoke.sh
#   JWT_SECRET=my-secret ./scripts/smoke.sh

set -uo pipefail

API="${API:-http://localhost:8080}"
JWT_SECRET="${JWT_SECRET:-local-dev-secret-change-me}"
USER_ID="${USER_ID:-00000000-0000-0000-0000-000000000001}"

# Response bodies go to a directory of this run's own, so two runs at once
# (a second checkout, the local gate) never read each other's files.
SMOKE_TMP="$(mktemp -d "${TMPDIR:-/tmp}/smoke.XXXXXX")"
trap 'rm -rf "$SMOKE_TMP"' EXIT

pass=0
fail=0

ok()   { printf "  \033[32m✓\033[0m %s\n" "$1"; pass=$((pass+1)); }
bad()  { printf "  \033[31m✗\033[0m %s\n    %s\n" "$1" "$2"; fail=$((fail+1)); }
step() { printf "\n\033[1m%s\033[0m\n" "$1"; }

# ---------- mint an HMAC JWT (HS256) ----------
TOKEN=$(python3 - "$USER_ID" "$JWT_SECRET" <<'PY'
import sys, json, time, hmac, hashlib, base64
def b64(b): return base64.urlsafe_b64encode(b).rstrip(b"=").decode()
sub, secret = sys.argv[1], sys.argv[2].encode()
header  = b64(json.dumps({"alg":"HS256","typ":"JWT"}).encode())
payload = b64(json.dumps({"sub":sub,"iat":int(time.time()),"exp":int(time.time())+300}).encode())
sig     = b64(hmac.new(secret, f"{header}.{payload}".encode(), hashlib.sha256).digest())
print(f"{header}.{payload}.{sig}")
PY
)
auth=(-H "Authorization: Bearer $TOKEN")

# ---------- 1. health ----------
step "1. /health"
code=$(curl -s -o /dev/null -w "%{http_code}" "$API/health")
[ "$code" = "200" ] && ok "/health → 200" || bad "/health → $code (is the container up?)" "$code"

# ---------- 2. settings: partial body preserves omitted values ----------
step "2. PUT /api/v1/settings applies only fields present in a partial body"
seed_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d '{"weekly_goal":5,"weight_unit":"kg","palette":"obsidianEmber"}')
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"palette":"abyssCerulean"}')
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$seed_status" = "200" ] && [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['weekly_goal']==5 and d['weight_unit']=='kg' and d['palette']=='abyssCerulean'" "$body" 2>/dev/null; then
  ok "partial update changed palette and preserved weekly_goal + weight_unit"
elif [ "$resp" = "401" ]; then
  bad "got 401 — JWKS is still enabled in the container; see header comment" "$body"
else
  bad "partial settings update lost or rejected omitted values (seed=$seed_status update=$resp)" "$body"
fi

# ---------- 2b. settings: Athletic UI palettes (contract 1.9.0) ----------
step "2b. PUT /api/v1/settings accepts irisViolet and every earlier palette"
palette_fail=""
for palette in obsidianEmber abyssCerulean mossChartreuse voltLime oliveCitrine slateMint irisViolet; do
  resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/settings" \
    "${auth[@]}" -H "Content-Type: application/json" -d "{\"palette\":\"$palette\"}")
  body=$(cat $SMOKE_TMP/smoke.body)
  if [ "$resp" != "200" ] || ! python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['palette']==sys.argv[2] and d['weekly_goal']==5 and d['weight_unit']=='kg'" "$body" "$palette" 2>/dev/null; then
    palette_fail="$palette → $resp $body"
    break
  fi
done
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/settings" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ -n "$palette_fail" ]; then
  bad "palette rejected or not returned" "$palette_fail"
elif [ "$resp" = "200" ] && python3 -c "import json,sys; assert json.loads(sys.argv[1])['palette']=='irisViolet'" "$body" 2>/dev/null; then
  ok "all seven palettes accepted; GET returns the stored irisViolet"
else
  bad "GET /api/v1/settings did not return the stored irisViolet ($resp)" "$body"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"palette":"neonGrape"}')
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['code']=='VALIDATION_ERROR' and d['details']['field']=='body'" "$body" 2>/dev/null; then
  ok "unknown palette → 422 VALIDATION_ERROR field=body"
else
  bad "unknown palette expected 422 VALIDATION_ERROR, got $resp" "$body"
fi

# ---------- 2c. settings: custom colours (contract 1.22.0) ----------
step "2c. PUT /api/v1/settings stores custom_colors and a later partial update keeps it"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d '{"custom_colors":{"active":true,"dark":{"accent":"#ff4fa3","background":"#0E1320","surface":"#1A2233","text":"#F4F6FB"},"light":null}}')
keep=$(curl -s -o $SMOKE_TMP/smoke.keep -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"palette":"voltLime"}')
body=$(cat $SMOKE_TMP/smoke.keep)
if [ "$resp" = "200" ] && [ "$keep" = "200" ] && python3 -c "import json,sys; c=json.loads(sys.argv[1])['custom_colors']; assert c['active'] is True and c['light'] is None and c['dark']['accent']=='#FF4FA3'" "$body" 2>/dev/null; then
  ok "custom_colors stored upper case and kept by a palette-only update"
else
  bad "custom_colors not stored or not kept (put=$resp keep=$keep)" "$body"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d '{"custom_colors":{"active":true,"dark":{"accent":"#F4A","background":"#0E1320","surface":"#1A2233","text":"#F4F6FB"}}}')
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['code']=='VALIDATION_ERROR' and d['details']['field']=='body'" "$body" 2>/dev/null; then
  ok "malformed colour → 422 VALIDATION_ERROR field=body"
else
  bad "malformed colour expected 422 VALIDATION_ERROR, got $resp" "$body"
fi

# ---------- 2d. settings: saved colours (contract 1.23.0) ----------
step "2d. PUT /api/v1/settings stores saved_colors upper case without repeats"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"saved_colors":["#ffe600","#0E1320","#FFE600"]}')
keep=$(curl -s -o $SMOKE_TMP/smoke.keep -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"palette":"voltLime"}')
body=$(cat $SMOKE_TMP/smoke.keep)
if [ "$resp" = "200" ] && [ "$keep" = "200" ] && python3 -c "import json,sys; assert json.loads(sys.argv[1])['saved_colors']==['#FFE600','#0E1320']" "$body" 2>/dev/null; then
  ok "saved_colors stored and kept by a palette-only update"
else
  bad "saved_colors not stored or not kept (put=$resp keep=$keep)" "$body"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"saved_colors":["#FFF"]}')
if [ "$resp" = "422" ]; then
  ok "malformed saved colour → 422"
else
  bad "malformed saved colour expected 422, got $resp" "$(cat $SMOKE_TMP/smoke.body)"
fi

# ---------- 3. settings: weekly_goal=1 must succeed ----------
step "3. PUT /api/v1/settings with weekly_goal=1 should 200 (onboarding regression)"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/settings" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d '{"weekly_goal":1,"weight_unit":"lb"}')
body=$(cat $SMOKE_TMP/smoke.body)
case "$resp" in
  200) ok "weekly_goal=1 accepted (body: $body)" ;;
  400) bad "weekly_goal=1 rejected — validator min reverted to 3?" "$body" ;;
  401) bad "401 — JWKS toggle issue, see header" "$body" ;;
  *)   bad "unexpected status $resp" "$body" ;;
esac

# ---------- 4. distribution shape ----------
step "4. GET /api/v1/stats/distribution returns {types: TypeDistribution[]}"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/stats/distribution" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" != "200" ]; then
  bad "expected 200, got $resp" "$body"
elif python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert isinstance(d, dict) and 'types' in d and (d['types'] is None or isinstance(d['types'], list))" "$body" 2>/dev/null; then
  ok "shape is {types: ...} as documented (body: $body)"
else
  bad "shape drift — client unwrap will break" "$body"
fi

# ---------- 5. exercise catalog ----------
step "5. GET /api/v1/exercises returns {exercises: [...]} with seeded catalog"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercises" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" != "200" ]; then
  bad "expected 200, got $resp" "$body"
elif python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert isinstance(d, dict) and isinstance(d.get('exercises'), list) and len(d['exercises']) > 50 and {'name','category','modality'} <= set(d['exercises'][0])" "$body" 2>/dev/null; then
  count=$(python3 -c "import json,sys; print(len(json.loads(sys.argv[1])['exercises']))" "$body")
  ok "catalog seeded with $count entries in documented shape"
else
  bad "catalog missing, under-seeded (<=50), or shape drift" "$(echo "$body" | head -c 200)"
fi

# ---------- 6. weekly plan round-trip ----------
step "6. PUT /api/v1/plan/weekly then GET /api/v1/plan returns it"
legacy_template_resp=$(curl -s -w $'\n%{http_code}' -X POST "$API/api/v1/templates" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d '{"name":"Smoke Legacy Strength","type_id":"legs","subtype_id":"strength","exercises":[{"name":"Smoke Legacy Squat","sort_order":1,"sets":3,"reps":5}]}')
legacy_template_status=${legacy_template_resp##*$'\n'}
legacy_template_body=${legacy_template_resp%$'\n'*}
legacy_template_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$legacy_template_body" 2>/dev/null || true)
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/plan/weekly" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d "{\"days\":[{\"weekday\":1,\"template_id\":\"$legacy_template_id\",\"rest\":false},{\"weekday\":3,\"rest\":true}]}" )
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$legacy_template_status" != "201" ] || [ -z "$legacy_template_id" ] || [ "$resp" != "200" ]; then
  bad "PUT weekly plan expected 200, got $resp" "$body"
else
  resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/plan" "${auth[@]}")
  body=$(cat $SMOKE_TMP/smoke.body)
  if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert isinstance(d.get('weekly'), list) and len(d['weekly'])==2 and isinstance(d.get('overrides'), list)" "$body" 2>/dev/null; then
    ok "weekly plan stored and returned (body: $(echo "$body" | head -c 120)...)"
  else
    bad "GET plan shape drift or wrong count" "$(echo "$body" | head -c 200)"
  fi
fi

# ---------- 7. exercise set history wired ----------
step "7. GET /api/v1/exercises/history returns an array"
rand=$(python3 -c "import uuid; print(uuid.uuid4())")
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercises/history?ids=$rand" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert isinstance(d, list)" "$body" 2>/dev/null; then
  ok "exercise history endpoint returns an array (body: $(echo "$body" | head -c 80))"
else
  bad "GET exercises/history expected 200 array, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 8. exercise records wired ----------
step "8. GET /api/v1/exercises/records returns an array"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercises/records?ids=$rand" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert isinstance(d, list)" "$body" 2>/dev/null; then
  ok "exercise records endpoint returns an array (body: $(echo "$body" | head -c 60))"
else
  bad "GET exercises/records expected 200 array, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 8b. exercise progression wired ----------
step "8b. GET /api/v1/exercises/progression returns an array and validates weeks"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercises/progression?ids=$rand&weeks=12" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert isinstance(d, list)" "$body" 2>/dev/null; then
  ok "exercise progression endpoint returns an array (body: $(echo "$body" | head -c 60))"
else
  bad "GET exercises/progression expected 200 array, got $resp" "$(echo "$body" | head -c 200)"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercises/progression?ids=$rand&weeks=53" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['details']['field']=='weeks'" "$body" 2>/dev/null; then
  ok "exercise progression rejects weeks=53 with field weeks"
else
  bad "GET exercises/progression?weeks=53 expected 422 field weeks, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 8b2. exercise sessions wired (contract 1.18.0) ----------
step "8b2. GET /api/v1/exercises/sessions returns a page and validates its query"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercises/sessions?exercise_id=$rand&name=smoke%20lift&limit=5" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert set(d)=={'sessions','next_before','heaviest'}; assert isinstance(d['sessions'], list)" "$body" 2>/dev/null; then
  ok "exercise sessions endpoint returns sessions, next_before, heaviest (body: $(echo "$body" | head -c 60))"
else
  bad "GET exercises/sessions expected 200 page, got $resp" "$(echo "$body" | head -c 200)"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercises/sessions" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['details']['field']=='exercise_id'" "$body" 2>/dev/null; then
  ok "exercise sessions rejects a request that names no lift"
else
  bad "GET exercises/sessions with no lift expected 422 field exercise_id, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 8b3. lift records wired (contract 1.27.0) ----------
step "8b3. GET /api/v1/exercises/lift-records returns an array and validates weeks"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercises/lift-records?weeks=12" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert isinstance(d, list); assert all(set(r)=={'name','catalog_id','names','kind','record','previous','other_best','weeks'} for r in d)" "$body" 2>/dev/null; then
  ok "lift records endpoint returns an array (body: $(echo "$body" | head -c 60))"
else
  bad "GET exercises/lift-records expected 200 array, got $resp" "$(echo "$body" | head -c 200)"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercises/lift-records?weeks=53" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['details']['field']=='weeks'" "$body" 2>/dev/null; then
  ok "lift records rejects weeks=53 with field weeks"
else
  bad "GET exercises/lift-records?weeks=53 expected 422 field weeks, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 8c. stretch library wired (contract 1.16.0) ----------
step "8c. GET /api/v1/stretching/library returns the library and PUT validates moves"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/stretching/library" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert set(d)=={'revision','moves','routines','updated_at'}; assert isinstance(d['revision'], int) and isinstance(d['moves'], list) and isinstance(d['routines'], list); assert d['revision']>0 or (d['moves']==[] and d['routines']==[] and d['updated_at'] is None)" "$body" 2>/dev/null; then
  ok "stretch library endpoint returns revision, moves, routines, updated_at (body: $(echo "$body" | head -c 60))"
else
  bad "GET stretching/library expected 200 library, got $resp" "$(echo "$body" | head -c 200)"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/stretching/library" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-stretch-bad" \
  -d '{"expected_revision":0,"operation_key":"smoke-stretch-bad","moves":[{"id":"couch","name":"Couch stretch","mode":"hold","hold_seconds":45}],"routines":[]}')
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['code']=='VALIDATION_ERROR' and d['details']['field']=='moves'" "$body" 2>/dev/null; then
  ok "stretch library rejects a move id without my- with field moves"
else
  bad "PUT stretching/library with a bad move expected 422 field moves, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 8d. weeks off wired (contract 1.17.0) ----------
step "8d. GET /api/v1/weeks-off lists weeks and PUT refuses a day that is not a Monday"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/weeks-off?from=2026-01-01&to=2026-12-31" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert set(d)=={'weeks_off'} and isinstance(d['weeks_off'], list)" "$body" 2>/dev/null; then
  ok "weeks off endpoint returns a weeks_off list (body: $(echo "$body" | head -c 60))"
else
  bad "GET weeks-off expected 200 list, got $resp" "$(echo "$body" | head -c 200)"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/weeks-off/2026-11-24" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['code']=='VALIDATION_ERROR' and d['details']['field']=='week_start'" "$body" 2>/dev/null; then
  ok "PUT weeks-off refuses a Tuesday with field week_start"
else
  bad "PUT weeks-off/2026-11-24 expected 422 field week_start, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 8e. exercise notes wired (contract 1.19.0) ----------
step "8e. GET /api/v1/exercise-notes lists notes and PUT refuses a missing exercise name"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/exercise-notes" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert set(d)=={'exercise_notes'} and isinstance(d['exercise_notes'], list)" "$body" 2>/dev/null; then
  ok "exercise notes endpoint returns an exercise_notes list (body: $(echo "$body" | head -c 60))"
else
  bad "GET exercise-notes expected 200 list, got $resp" "$(echo "$body" | head -c 200)"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/exercise-notes" "${auth[@]}" \
  -H "Content-Type: application/json" -d '{"note":"seat height 4"}')
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['code']=='VALIDATION_ERROR' and d['details']['field']=='exercise_name'" "$body" 2>/dev/null; then
  ok "PUT exercise-notes refuses a missing name with field exercise_name"
else
  bad "PUT exercise-notes without a name expected 422 field exercise_name, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 8f. program recap wired (contract 1.20.0) ----------
step "8f. GET /api/v1/programs/{id}/recap answers 404 NOT_FOUND for an unknown program"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/programs/00000000-0000-4000-8000-000000000000/recap" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "404" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['code']=='NOT_FOUND'" "$body" 2>/dev/null; then
  ok "program recap route is wired and hides an unknown program"
else
  bad "GET programs/{id}/recap expected 404 NOT_FOUND envelope, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 8g. supersets and circuits (contract 1.25.0) ----------
step "8g. a saved workout keeps a superset, clears a group of one, and refuses members that are apart"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/templates" "${auth[@]}" \
  -H "Content-Type: application/json" \
  -d '{"name":"Smoke Superset","type_id":"push","subtype_id":"hypertrophy","exercises":[{"name":"Smoke Bench","sort_order":1,"sets":3,"reps":8,"superset_group":1},{"name":"Smoke Row","sort_order":2,"sets":3,"reps":10,"superset_group":1},{"name":"Smoke Curl","sort_order":3,"sets":2,"reps":12,"superset_group":7}]}')
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "201" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert [e['superset_group'] for e in d['exercises']]==[1,1,None]" "$body" 2>/dev/null; then
  ok "POST /templates returns superset_group on every exercise: [1, 1, null]"
else
  bad "POST templates with a superset expected 201 and groups [1,1,null], got $resp" "$(echo "$body" | head -c 300)"
fi
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/templates" "${auth[@]}" \
  -H "Content-Type: application/json" \
  -d '{"name":"Smoke Apart","type_id":"push","subtype_id":"hypertrophy","exercises":[{"name":"Smoke Bench","sort_order":1,"sets":3,"reps":8,"superset_group":1},{"name":"Smoke Curl","sort_order":2,"sets":2,"reps":12},{"name":"Smoke Row","sort_order":3,"sets":3,"reps":10,"superset_group":1}]}')
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['code']=='VALIDATION_ERROR' and d['details']['field']=='exercises'" "$body" 2>/dev/null; then
  ok "POST /templates refuses a superset whose members are apart with field exercises"
else
  bad "POST templates with members apart expected 422 field exercises, got $resp" "$(echo "$body" | head -c 300)"
fi

# ---------- 9. weekly volume series ----------
step "9. GET /api/v1/stats/volume?weeks=4 returns a 4-week series"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/stats/volume?weeks=4" "${auth[@]}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert isinstance(d, list) and len(d)==4 and {'week_start','volume'} <= set(d[0])" "$body" 2>/dev/null; then
  ok "volume returns a continuous 4-week series (body: $(echo "$body" | head -c 80))"
else
  bad "GET stats/volume expected 200 4-week series, got $resp" "$(echo "$body" | head -c 200)"
fi

# ---------- 10. goal-based training happy path ----------
step "10. Goal profile → starter program → scheduled workout → participation"
profile_op="smoke-profile-v1"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/training-profile" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $profile_op" \
  -d "{\"primary_goal\":\"strength\",\"available_days\":[1,4],\"usual_activity\":\"moderate\",\"experience\":\"beginner\",\"equipment\":[\"bodyweight\"],\"session_duration_minutes\":45,\"timezone\":\"UTC\",\"preferences\":{},\"expected_revision\":0,\"operation_key\":\"$profile_op\"}")
body=$(cat $SMOKE_TMP/smoke.body)
if [ "$resp" != "200" ] || ! python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['primary_goal']=='strength' and d['revision']>=1" "$body" 2>/dev/null; then
  bad "training profile expected 200 with primary_goal=strength, got $resp" "$(echo "$body" | head -c 240)"
else
  ok "training profile persisted primary_goal=strength"
  profile_initial_body=$body
  profile_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$body")
  profile_advance_op="smoke-profile-v2"
  profile_advance_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/training-profile" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $profile_advance_op" \
    -d "{\"session_duration_minutes\":50,\"expected_revision\":$profile_revision,\"operation_key\":\"$profile_advance_op\"}")
  profile_replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/training-profile" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $profile_op" \
    -d "{\"primary_goal\":\"strength\",\"available_days\":[1,4],\"usual_activity\":\"moderate\",\"experience\":\"beginner\",\"equipment\":[\"bodyweight\"],\"session_duration_minutes\":45,\"timezone\":\"UTC\",\"preferences\":{},\"expected_revision\":0,\"operation_key\":\"$profile_op\"}")
  profile_replay_body=$(cat $SMOKE_TMP/smoke.body)
  profile_conflict_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/training-profile" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $profile_op" \
    -d "{\"primary_goal\":\"strength\",\"available_days\":[1,4],\"usual_activity\":\"moderate\",\"experience\":\"beginner\",\"equipment\":[\"bodyweight\"],\"session_duration_minutes\":46,\"timezone\":\"UTC\",\"preferences\":{},\"expected_revision\":0,\"operation_key\":\"$profile_op\"}")
  profile_conflict_body=$(cat $SMOKE_TMP/smoke.body)
  profile_current_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/training-profile" "${auth[@]}")
  profile_current_body=$(cat $SMOKE_TMP/smoke.body)
  if [ "$profile_advance_status" = "200" ] && [ "$profile_replay_status" = "200" ] && [ "$profile_conflict_status" = "409" ] && [ "$profile_current_status" = "200" ] && \
    python3 -c "import json,sys; original,replay,conflict,current=map(json.loads,sys.argv[1:]); assert original==replay and conflict['code']=='IDEMPOTENCY_CONFLICT' and current['session_duration_minutes']==50 and current['revision']>original['revision']" "$profile_initial_body" "$profile_replay_body" "$profile_conflict_body" "$profile_current_body" 2>/dev/null; then
    ok "profile retry replayed the original response after a later revision without reverting state"
  else
    bad "profile exact replay failed (advance=$profile_advance_status replay=$profile_replay_status conflict=$profile_conflict_status current=$profile_current_status)" "$(echo "$profile_current_body" | head -c 280)"
  fi

  # The runtime image must carry the IANA timezone database: without it every
  # zone except UTC fails validation in the container while passing on a
  # developer machine. Later steps derive their dates in UTC, so the profile
  # goes back to UTC whether or not the non-UTC save succeeded.
  tz_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$profile_current_body" 2>/dev/null || echo 0)
  tz_set_op="smoke-profile-tz-set"
  tz_set_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/training-profile" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $tz_set_op" \
    -d "{\"timezone\":\"America/New_York\",\"expected_revision\":$tz_revision,\"operation_key\":\"$tz_set_op\"}")
  tz_set_body=$(cat $SMOKE_TMP/smoke.body)
  tz_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$tz_set_body" 2>/dev/null || echo "$tz_revision")
  tz_reset_op="smoke-profile-tz-reset"
  tz_reset_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/training-profile" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $tz_reset_op" \
    -d "{\"timezone\":\"UTC\",\"expected_revision\":$tz_revision,\"operation_key\":\"$tz_reset_op\"}")
  tz_reset_body=$(cat $SMOKE_TMP/smoke.body)
  if [ "$tz_set_status" = "200" ] && [ "$tz_reset_status" = "200" ] && \
    python3 -c "import json,sys; s,r=map(json.loads,sys.argv[1:]); assert s['timezone']=='America/New_York' and r['timezone']=='UTC' and r['revision']>s['revision']" "$tz_set_body" "$tz_reset_body" 2>/dev/null; then
    ok "training profile accepted a non-UTC IANA timezone, then returned to UTC"
  else
    bad "non-UTC timezone save failed (set=$tz_set_status reset=$tz_reset_status); is the timezone database in the image?" "$(echo "$tz_set_body" | head -c 240)"
  fi

  adopt_op="smoke-adopt-legacy-v1"
  adopt_payload="{\"operation_key\":\"$adopt_op\",\"expected_revision\":0}"
  curl -s -w $'\n%{http_code}' -X POST "$API/api/v1/programs/adopt-legacy" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $adopt_op" -d "$adopt_payload" > $SMOKE_TMP/smoke.adopt.1 &
  adopt_pid_1=$!
  curl -s -w $'\n%{http_code}' -X POST "$API/api/v1/programs/adopt-legacy" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $adopt_op" -d "$adopt_payload" > $SMOKE_TMP/smoke.adopt.2 &
  adopt_pid_2=$!
  wait "$adopt_pid_1"
  wait "$adopt_pid_2"
  adopt_result=$(cat $SMOKE_TMP/smoke.adopt.1)
  adopt_status=${adopt_result##*$'\n'}
  adopt_body=${adopt_result%$'\n'*}
  adopt_replay_result=$(cat $SMOKE_TMP/smoke.adopt.2)
  adopt_replay_status=${adopt_replay_result##*$'\n'}
  adopt_replay_body=${adopt_replay_result%$'\n'*}
  adopt_program_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['program']['id'])" "$adopt_body" 2>/dev/null || true)
  adopt_again_op="smoke-adopt-legacy-v2"
  adopt_again_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/programs/adopt-legacy" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $adopt_again_op" \
    -d "{\"operation_key\":\"$adopt_again_op\",\"expected_revision\":0}")
  adopt_again_body=$(cat $SMOKE_TMP/smoke.body)
  if [ "$adopt_status" = "200" ] && [ "$adopt_replay_status" = "200" ] && [ "$adopt_again_status" = "200" ] && [ -n "$adopt_program_id" ] && \
    python3 -c "import json,sys; a,r,n=map(json.loads,sys.argv[1:]); assert a==r and a['adopted'] is True and n['adopted'] is False and a['program']['id']==n['program']['id'] and len(a['schedule'])==1" "$adopt_body" "$adopt_replay_body" "$adopt_again_body" 2>/dev/null; then
    ok "concurrent legacy adoption created once; exact replay and later retry created no duplicates"
  else
    bad "legacy adoption/replay failed (create=$adopt_status replay=$adopt_replay_status again=$adopt_again_status)" "$(echo "$adopt_again_body" | head -c 280)"
  fi

  range_ok_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/schedule?from=2030-01-01&to=2031-01-01" "${auth[@]}")
  range_reject_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/schedule?from=2030-01-01&to=2031-01-02" "${auth[@]}")
  range_reject_body=$(cat $SMOKE_TMP/smoke.body)
  if [ "$range_ok_status" = "200" ] && [ "$range_reject_status" = "422" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['details']['field']=='range'" "$range_reject_body" 2>/dev/null; then
    ok "366 inclusive dates accepted and 367 rejected with field=range"
  else
    bad "shared range boundary failed (366=$range_ok_status 367=$range_reject_status)" "$range_reject_body"
  fi

  resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/starter-programs?primary_goal=strength&available_days=2&experience=beginner&equipment=bodyweight&session_duration_minutes=45" "${auth[@]}")
  body=$(cat $SMOKE_TMP/smoke.body)
  starter_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['starter_programs'][0]['id'])" "$body" 2>/dev/null || true)
  starter_version=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['starter_programs'][0]['version'])" "$body" 2>/dev/null || true)
  if [ "$resp" != "200" ] || [ -z "$starter_id" ]; then
    bad "starter-programs returned no deterministic strength candidate" "$(echo "$body" | head -c 240)"
  else
    clone_op="smoke-clone-strength-v1"
    resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/programs/from-starter" \
      "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $clone_op" \
      -d "{\"starter_program_id\":\"$starter_id\",\"starter_version\":$starter_version,\"name\":\"Smoke Strength\",\"operation_key\":\"$clone_op\"}")
    body=$(cat $SMOKE_TMP/smoke.body)
    program_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$body" 2>/dev/null || true)
    program_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$body" 2>/dev/null || true)
    if [ "$resp" != "201" ] || [ -z "$program_id" ]; then
      bad "starter copy expected 201 Program, got $resp" "$(echo "$body" | head -c 240)"
    else
      read -r week_from week_to <<EOF
$(python3 - <<'PY'
from datetime import date, timedelta
today=date.today(); monday=today+timedelta(days=(7-today.weekday())%7)
print(monday.isoformat(), (monday+timedelta(days=6)).isoformat())
PY
)
EOF
      materialize_op="smoke-materialize-week-v1"
      resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/schedule/materialize" \
        "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $materialize_op" \
        -d "{\"program_id\":\"$program_id\",\"from\":\"$week_from\",\"to\":\"$week_to\",\"operation_key\":\"$materialize_op\",\"expected_revision\":$program_revision}")
      body=$(cat $SMOKE_TMP/smoke.body)
      workout_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['scheduled_workouts'][0]['id'])" "$body" 2>/dev/null || true)
      set_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['scheduled_workouts'][0]['required_sets'][0]['id'])" "$body" 2>/dev/null || true)
      correction_set_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['scheduled_workouts'][0]['required_sets'][1]['id'])" "$body" 2>/dev/null || true)
      set_catalog_json=$(python3 -c "import json,sys; value=json.loads(sys.argv[1])['scheduled_workouts'][0]['required_sets'][0].get('catalog_id'); print(json.dumps(value))" "$body" 2>/dev/null || echo null)
      workout_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['scheduled_workouts'][0]['revision'])" "$body" 2>/dev/null || true)
      if [ "$resp" != "201" ] || [ -z "$workout_id" ] || [ -z "$set_id" ] || [ -z "$correction_set_id" ]; then
        bad "schedule materialize expected dated scheduled_workout, got $resp" "$(echo "$body" | head -c 280)"
      else
        foreign_set_id=$(python3 -c "import uuid; print(uuid.uuid4())")
        rollback_op="smoke-required-rollback-v1"
        rollback_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/scheduled-workouts/$workout_id/sets/$foreign_set_id" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $rollback_op" \
          -d "{\"operation_key\":\"$rollback_op\",\"expected_revision\":$workout_revision,\"actual_reps\":10,\"completed\":true}")
        rollback_sessions_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/workout-sessions?from=$week_from&to=$week_to" "${auth[@]}")
        rollback_sessions_body=$(cat $SMOKE_TMP/smoke.body)
        if [ "$rollback_status" = "404" ] && [ "$rollback_sessions_status" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert not any(x.get('scheduled_workout_id')==sys.argv[2] for x in d['workout_sessions'])" "$rollback_sessions_body" "$workout_id" 2>/dev/null; then
          ok "failed required-set mutation rolled back lazy session creation"
        else
          bad "required-set rollback failed (mutation=$rollback_status sessions=$rollback_sessions_status)" "$(echo "$rollback_sessions_body" | head -c 280)"
        fi

        set_op="smoke-check-required-v1"
        resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/scheduled-workouts/$workout_id/sets/$set_id" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $set_op" \
          -d "{\"operation_key\":\"$set_op\",\"expected_revision\":$workout_revision,\"actual_reps\":10,\"completed\":true}")
        body=$(cat $SMOKE_TMP/smoke.body)
        required_status=$resp
        required_body=$body
        required_revision=$workout_revision
        workout_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$body" 2>/dev/null || true)
        extra_op="smoke-extra-set-v1"
        resp_extra=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/scheduled-workouts/$workout_id/extra-sets" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $extra_op" \
          -d "{\"operation_key\":\"$extra_op\",\"expected_revision\":$workout_revision,\"exercise_id\":$set_catalog_json,\"exercise_name\":\"Air Squat\",\"exercise_category\":\"legs\",\"exercise_modality\":\"strength\",\"set_index\":1,\"actual_reps\":20,\"completed\":true}")
        body=$(cat $SMOKE_TMP/smoke.body)
        extra_body=$body
        workout_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$body" 2>/dev/null || true)
        complete_op="smoke-complete-incomplete-v1"
        resp_complete=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/scheduled-workouts/$workout_id/complete" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $complete_op" \
          -d "{\"operation_key\":\"$complete_op\",\"expected_revision\":$workout_revision}")
        body=$(cat $SMOKE_TMP/smoke.body)
        complete_body=$body
        complete_revision=$workout_revision
        finalized_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$body" 2>/dev/null || true)
        status=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['status'])" "$body" 2>/dev/null || true)

        correction_op="smoke-correct-finalized-v1"
        correction_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/scheduled-workouts/$workout_id/sets/$correction_set_id" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $correction_op" \
          -d "{\"operation_key\":\"$correction_op\",\"expected_revision\":$finalized_revision,\"actual_reps\":8,\"completed\":true}")
        correction_body=$(cat $SMOKE_TMP/smoke.body)
        correction_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$correction_body" 2>/dev/null || true)
        target_op="smoke-target-finalized-v1"
        target_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PATCH "$API/api/v1/scheduled-workouts/$workout_id/sets/$correction_set_id/target" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $target_op" \
          -d "{\"operation_key\":\"$target_op\",\"expected_revision\":$correction_revision,\"target_reps\":9}")
        target_body=$(cat $SMOKE_TMP/smoke.body)
        finalized_extra_op="smoke-extra-finalized-v1"
        finalized_extra_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/scheduled-workouts/$workout_id/extra-sets" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $finalized_extra_op" \
          -d "{\"operation_key\":\"$finalized_extra_op\",\"expected_revision\":$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$target_body" 2>/dev/null || true),\"exercise_id\":null,\"exercise_name\":\"Too late\",\"exercise_category\":\"legs\",\"exercise_modality\":\"strength\",\"set_index\":2,\"completed\":true}")

        required_replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/scheduled-workouts/$workout_id/sets/$set_id" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $set_op" \
          -d "{\"operation_key\":\"$set_op\",\"expected_revision\":$required_revision,\"actual_reps\":10,\"completed\":true}")
        required_replay_body=$(cat $SMOKE_TMP/smoke.body)
        required_conflict_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/scheduled-workouts/$workout_id/sets/$set_id" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $set_op" \
          -d "{\"operation_key\":\"$set_op\",\"expected_revision\":$required_revision,\"actual_reps\":9,\"completed\":true}")
        required_conflict_body=$(cat $SMOKE_TMP/smoke.body)
        complete_replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/scheduled-workouts/$workout_id/complete" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $complete_op" \
          -d "{\"operation_key\":\"$complete_op\",\"expected_revision\":$complete_revision}")
        complete_replay_body=$(cat $SMOKE_TMP/smoke.body)
        resp_part=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/participation?from=$week_from&to=$week_to" "${auth[@]}")
        participation_body=$(cat $SMOKE_TMP/smoke.body)
        if [ "$required_status" = "200" ] && [ "$resp_extra" = "201" ] && [ "$resp_complete" = "200" ] && [ "$status" = "incomplete" ] && [ "$correction_status" = "200" ] && [ "$target_status" = "200" ] && [ "$finalized_extra_status" = "409" ] && [ "$required_replay_status" = "200" ] && [ "$required_conflict_status" = "409" ] && [ "$complete_replay_status" = "200" ] && [ "$resp_part" = "200" ] && \
          python3 -c "import json,sys; original,replay,extra,complete,correction,target,complete_replay,conflict,participation=map(json.loads,sys.argv[1:]); assert original==replay and complete==complete_replay and correction['finalized_at']==complete['finalized_at'] and correction['status']=='incomplete' and target['status']=='incomplete' and all(x.get('exercise_id') is None for x in extra['extra_sets']) and conflict['code']=='IDEMPOTENCY_CONFLICT' and any(x['participated'] for x in participation['participation'])" "$required_body" "$required_replay_body" "$extra_body" "$complete_body" "$correction_body" "$target_body" "$complete_replay_body" "$required_conflict_body" "$participation_body" 2>/dev/null; then
          ok "retries stayed exact; history corrections preserved finalization and participation"
        else
          bad "goal training lifecycle failed (set=$required_status/$required_replay_status/$required_conflict_status extra=$resp_extra/$finalized_extra_status complete=$resp_complete/$complete_replay_status correction=$correction_status/$target_status status=$status participation=$resp_part)" "$(echo "$participation_body" | head -c 280)"
        fi
        # Missed-workout resolution routes: an incomplete workout cannot be
        # skipped, unskipping an unresolved workout is a no-op, and the
        # Idempotency-Key contract applies.
        resolved_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$correction_body" 2>/dev/null || true)
        target_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$target_body" 2>/dev/null || echo "$resolved_revision")
        skip_op="smoke-skip-incomplete-v1"
        skip_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/scheduled-workouts/$workout_id/skip" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $skip_op" \
          -d "{\"operation_key\":\"$skip_op\",\"expected_revision\":$target_revision}")
        skip_body=$(cat $SMOKE_TMP/smoke.body)
        unskip_op="smoke-unskip-unresolved-v1"
        unskip_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/scheduled-workouts/$workout_id/unskip" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $unskip_op" \
          -d "{\"operation_key\":\"$unskip_op\",\"expected_revision\":$target_revision}")
        unskip_body=$(cat $SMOKE_TMP/smoke.body)
        mismatch_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/scheduled-workouts/$workout_id/skip" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: other-key" \
          -d "{\"operation_key\":\"$skip_op\",\"expected_revision\":$target_revision}")
        missing_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/scheduled-workouts/$(python3 -c 'import uuid; print(uuid.uuid4())')/skip" \
          "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-skip-missing-v1" \
          -d "{\"operation_key\":\"smoke-skip-missing-v1\",\"expected_revision\":1}")
        if [ "$skip_status" = "409" ] && [ "$unskip_status" = "200" ] && [ "$mismatch_status" = "422" ] && [ "$missing_status" = "404" ] && \
          python3 -c "import json,sys; skip,unskip=map(json.loads,sys.argv[1:]); assert skip['code']=='RESOLUTION_CONFLICT' and skip['resource']['status']=='incomplete' and 'resolution' not in unskip" "$skip_body" "$unskip_body" 2>/dev/null; then
          ok "missed-workout resolution routes enforce outcome, idempotency key, and ownership"
        else
          bad "resolution routes failed (skip=$skip_status unskip=$unskip_status mismatch=$mismatch_status missing=$missing_status)" "$(echo "$skip_body" | head -c 240)"
        fi
      fi
    fi
  fi
fi

# ---------- 11. off-plan session keeps date identity separate ----------
step "11. POST two off-plan workout_sessions on one date returns distinct UUIDs"
session_date=$(python3 -c "from datetime import date; print(date.today().isoformat())")
session_ids=""
for suffix in a b; do
  session_op="smoke-off-plan-$suffix-v1"
  session_payload="{\"scheduled_workout_id\":null,\"date\":\"$session_date\",\"name\":\"Off-plan $suffix\",\"operation_key\":\"$session_op\",\"expected_revision\":0}"
  resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/workout-sessions" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $session_op" \
    -d "$session_payload")
  body=$(cat $SMOKE_TMP/smoke.body)
  session_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$body" 2>/dev/null || true)
  [ "$resp" = "201" ] && session_ids="$session_ids $session_id"
  if [ "$suffix" = "a" ]; then
    first_session_id=$session_id
    first_session_body=$body
    first_session_status=$resp
    first_session_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$body" 2>/dev/null || true)
    first_session_replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/workout-sessions" \
      "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $session_op" -d "$session_payload")
    first_session_replay_body=$(cat $SMOKE_TMP/smoke.body)
  fi
done
if [ "$(echo "$session_ids" | xargs -n1 | sort -u | wc -l | tr -d ' ')" = "2" ] && [ "$first_session_status" = "201" ] && [ "$first_session_replay_status" = "201" ] && \
  python3 -c "import json,sys; assert json.loads(sys.argv[1])==json.loads(sys.argv[2])" "$first_session_body" "$first_session_replay_body" 2>/dev/null; then
  ok "multiple off-plan session UUIDs coexist and create replay is exact"
else
  bad "expected two distinct off-plan workout session IDs" "$session_ids"
fi

session_complete_op="smoke-complete-session-v1"
session_complete_payload="{\"status\":\"completed\",\"operation_key\":\"$session_complete_op\",\"expected_revision\":$first_session_revision}"
session_complete_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PATCH "$API/api/v1/workout-sessions/$first_session_id" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $session_complete_op" -d "$session_complete_payload")
session_complete_body=$(cat $SMOKE_TMP/smoke.body)
session_complete_replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PATCH "$API/api/v1/workout-sessions/$first_session_id" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $session_complete_op" -d "$session_complete_payload")
session_complete_replay_body=$(cat $SMOKE_TMP/smoke.body)
session_complete_conflict_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PATCH "$API/api/v1/workout-sessions/$first_session_id" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $session_complete_op" \
  -d "{\"status\":\"active\",\"operation_key\":\"$session_complete_op\",\"expected_revision\":$first_session_revision}")
session_complete_conflict_body=$(cat $SMOKE_TMP/smoke.body)
session_participation_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/participation?from=$session_date&to=$session_date" "${auth[@]}")
session_participation_body=$(cat $SMOKE_TMP/smoke.body)
if [ "$session_complete_status" = "200" ] && [ "$session_complete_replay_status" = "200" ] && [ "$session_complete_conflict_status" = "409" ] && [ "$session_participation_status" = "200" ] && \
  python3 -c "import json,sys; a,r,c,p=map(json.loads,sys.argv[1:]); assert a==r and a['status']=='completed' and c['code']=='IDEMPOTENCY_CONFLICT' and any(x['date']==a['date'] and x['participated'] for x in p['participation'])" "$session_complete_body" "$session_complete_replay_body" "$session_complete_conflict_body" "$session_participation_body" 2>/dev/null; then
  ok "session completion replayed exactly and participation committed atomically"
else
  bad "session completion acceptance failed (complete=$session_complete_status replay=$session_complete_replay_status conflict=$session_complete_conflict_status participation=$session_participation_status)" "$(echo "$session_participation_body" | head -c 280)"
fi

# ---------- 12. lossless day-log partial updates ----------
step "12. Partial day-log edits preserve unrelated workout detail"
log_date="2026-01-15"
template_resp=$(curl -s -w $'\n%{http_code}' -X POST "$API/api/v1/templates" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d '{"name":"Smoke Lossless Log","type_id":"push","subtype_id":"hypertrophy","exercises":[{"name":"Smoke Bench Press","sort_order":1,"sets":3,"reps":8}]}')
template_status=${template_resp##*$'\n'}
template_body=${template_resp%$'\n'*}
template_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$template_body" 2>/dev/null || true)
exercise_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['exercises'][0]['id'])" "$template_body" 2>/dev/null || true)

create_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/logs" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d "{\"date\":\"$log_date\",\"type_id\":\"push\",\"subtype_id\":\"hypertrophy\",\"template_id\":\"$template_id\",\"session_notes\":\"original\",\"overrides\":[{\"exercise_id\":\"$exercise_id\",\"actual_sets\":3,\"actual_reps\":8,\"actual_weight\":135,\"notes\":\"original override\",\"skipped\":false}],\"set_logs\":[{\"exercise_id\":\"$exercise_id\",\"set_index\":1,\"target_reps\":8,\"target_weight\":135,\"actual_reps\":8,\"actual_weight\":135,\"duration_seconds\":null,\"completed\":true}]}")

notes_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/logs/$log_date" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"session_notes":"notes only"}')
notes_body=$(cat $SMOKE_TMP/smoke.body)
notes_preserved=false
if [ "$notes_status" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['session_notes']=='notes only' and len(d['overrides'])==1 and len(d['set_logs'])==1 and d['set_logs'][0]['actual_reps']==8" "$notes_body" 2>/dev/null; then
  notes_preserved=true
fi

overrides_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/logs/$log_date" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d "{\"overrides\":[{\"exercise_id\":\"$exercise_id\",\"actual_sets\":4,\"actual_reps\":6,\"actual_weight\":145,\"notes\":\"override only\",\"skipped\":false}]}")
overrides_body=$(cat $SMOKE_TMP/smoke.body)
overrides_preserved=false
if [ "$overrides_status" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['session_notes']=='notes only' and len(d['overrides'])==1 and d['overrides'][0]['actual_sets']==4 and len(d['set_logs'])==1 and d['set_logs'][0]['actual_reps']==8" "$overrides_body" 2>/dev/null; then
  overrides_preserved=true
fi

foreign_exercise_id=$(python3 -c "import uuid; print(uuid.uuid4())")
rollback_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/logs/$log_date" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d "{\"set_logs\":[{\"exercise_id\":\"$foreign_exercise_id\",\"set_index\":1,\"actual_reps\":5,\"completed\":true}]}")
readback_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/logs/$log_date" "${auth[@]}")
rollback_body=$(cat $SMOKE_TMP/smoke.body)
rollback_preserved=false
if [ "$rollback_status" = "422" ] && [ "$readback_status" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['session_notes']=='notes only' and len(d['overrides'])==1 and len(d['set_logs'])==1 and d['set_logs'][0]['actual_reps']==8" "$rollback_body" 2>/dev/null; then
  rollback_preserved=true
fi

clear_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/logs/$log_date" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"set_logs":[]}')
clear_body=$(cat $SMOKE_TMP/smoke.body)
if [ "$template_status" = "201" ] && [ "$create_status" = "201" ] && [ "$notes_preserved" = true ] && [ "$overrides_preserved" = true ] && [ "$rollback_preserved" = true ] && [ "$clear_status" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d['session_notes']=='notes only' and len(d['overrides'])==1 and len(d.get('set_logs',[]))==0" "$clear_body" 2>/dev/null; then
  ok "partial edits preserved detail; failed replacement rolled back; explicit [] cleared only set_logs"
else
  bad "lossless day-log acceptance failed (template=$template_status create=$create_status notes=$notes_status overrides=$overrides_status rollback=$rollback_status/$readback_status clear=$clear_status)" "$(echo "$clear_body" | head -c 280)"
fi

# ---------- 12b. keyed day-log create replays ----------
step "12b. POST /api/v1/logs with an operation key creates one log and replays it"
log_once_op="smoke-log-once-v1"
log_once_payload="{\"date\":\"2026-01-16\",\"type_id\":\"push\",\"subtype_id\":\"hypertrophy\",\"template_id\":\"$template_id\",\"set_logs\":[{\"exercise_id\":\"$exercise_id\",\"set_index\":1,\"target_reps\":8,\"target_weight\":135,\"actual_reps\":8,\"actual_weight\":135,\"duration_seconds\":null,\"completed\":true}],\"operation_key\":\"$log_once_op\"}"
log_once_first=$(curl -s -w $'\n%{http_code}' -X POST "$API/api/v1/logs" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $log_once_op" -d "$log_once_payload")
log_once_replay=$(curl -s -w $'\n%{http_code}' -X POST "$API/api/v1/logs" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $log_once_op" -d "$log_once_payload")
log_once_changed_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/logs" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $log_once_op" \
  -d "${log_once_payload/\"actual_reps\":8/\"actual_reps\":9}")
log_once_changed_body=$(cat $SMOKE_TMP/smoke.body)
log_once_mismatch_status=$(curl -s -o /dev/null -w "%{http_code}" -X POST "$API/api/v1/logs" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-log-other" -d "$log_once_payload")
if [ "${log_once_first##*$'\n'}" = "201" ] && [ "${log_once_replay##*$'\n'}" = "201" ] \
  && python3 -c "import json,sys; a=json.loads(sys.argv[1]); b=json.loads(sys.argv[2]); assert a['id']==b['id'] and a['logged_at']==b['logged_at']" "${log_once_first%$'\n'*}" "${log_once_replay%$'\n'*}" 2>/dev/null \
  && [ "$log_once_changed_status" = "409" ] && echo "$log_once_changed_body" | grep -q IDEMPOTENCY_CONFLICT \
  && [ "$log_once_mismatch_status" = "422" ]; then
  ok "keyed create replayed the same log; changed payload 409; mismatched key 422"
else
  bad "keyed day-log acceptance failed (first=${log_once_first##*$'\n'} replay=${log_once_replay##*$'\n'} changed=$log_once_changed_status mismatch=$log_once_mismatch_status)" "$(echo "$log_once_changed_body" | head -c 280)"
fi

# ---------- 12c. exercises added during an off-plan workout (contract 1.30.0) ----------
step "12c. POST /api/v1/logs stores an exercise added during the workout and names the contract"
added_op="smoke-log-added-v1"
added_payload="{\"date\":\"2026-01-17\",\"type_id\":\"push\",\"subtype_id\":\"hypertrophy\",\"template_id\":\"$template_id\",\"set_logs\":[{\"exercise_id\":\"$exercise_id\",\"set_index\":1,\"actual_reps\":8,\"actual_weight\":135,\"completed\":true},{\"exercise_name\":\"  Smoke   Cable Fly \",\"exercise_category\":\"push\",\"exercise_modality\":\"strength\",\"set_index\":1,\"actual_reps\":12,\"actual_weight\":30,\"completed\":true},{\"exercise_name\":\"Smoke Cable Fly\",\"exercise_category\":\"push\",\"exercise_modality\":\"strength\",\"set_index\":2,\"actual_reps\":10,\"actual_weight\":35,\"completed\":true}],\"operation_key\":\"$added_op\"}"
added_status=$(curl -s -D $SMOKE_TMP/smoke.headers -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/logs" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $added_op" -d "$added_payload")
added_contract=$(grep -i '^x-gympulse-contract:' $SMOKE_TMP/smoke.headers | tr -d '\r' | awk '{print $2}')
added_read_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/logs/2026-01-17" "${auth[@]}")
added_read_body=$(cat $SMOKE_TMP/smoke.body)
added_nameless_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/logs" \
  "${auth[@]}" -H "Content-Type: application/json" \
  -d "{\"date\":\"2026-01-18\",\"type_id\":\"push\",\"subtype_id\":\"hypertrophy\",\"template_id\":\"$template_id\",\"set_logs\":[{\"set_index\":1,\"actual_reps\":8,\"completed\":true}]}")
added_nameless_body=$(cat $SMOKE_TMP/smoke.body)
if [ "$added_status" = "201" ] && [ "$added_read_status" = "200" ] && [ "$added_nameless_status" = "422" ] \
  && python3 -c "
import json,sys
contract, read, refused = sys.argv[1], json.loads(sys.argv[2]), json.loads(sys.argv[3])
assert tuple(map(int, contract.split('.'))) >= (1, 30, 0)
sets = [(s['exercise_name'], s['set_index'], s['exercise_id'] is None) for s in read['set_logs']]
assert sets == [('Smoke Bench Press', 1, False), ('Smoke Cable Fly', 1, True), ('Smoke Cable Fly', 2, True)], sets
assert refused['code'] == 'VALIDATION_ERROR' and refused['details']['field'] == 'set_logs'
" "$added_contract" "$added_read_body" "$added_nameless_body" 2>/dev/null; then
  ok "added exercise stored after the saved workout's sets under its cleaned name; X-GymPulse-Contract $added_contract; a set with no exercise 422"
else
  bad "added-exercise acceptance failed (create=$added_status read=$added_read_status nameless=$added_nameless_status contract=$added_contract)" "$(echo "$added_read_body" | head -c 280)"
fi

# ---------- 13. completed sport activity ----------
step "13. POST /api/v1/sport-activities is idempotent and preserves participation"
sport_op="smoke-sport-v1"
sport_payload="{\"date\":\"$session_date\",\"sport_id\":\"basketball\",\"sport_name\":\"Basketball\",\"duration_minutes\":60,\"notes\":\"Smoke pickup game\",\"operation_key\":\"$sport_op\"}"
sport_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $sport_op" \
  -d "$sport_payload")
sport_body=$(cat $SMOKE_TMP/smoke.body)
sport_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$sport_body" 2>/dev/null || true)
sport_replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $sport_op" \
  -d "$sport_payload")
sport_replay_body=$(cat $SMOKE_TMP/smoke.body)
sport_list_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/sport-activities?from=$session_date&to=$session_date" "${auth[@]}")
sport_list_body=$(cat $SMOKE_TMP/smoke.body)
sport_part_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/participation?from=$session_date&to=$session_date" "${auth[@]}")
sport_part_body=$(cat $SMOKE_TMP/smoke.body)
if [ "$sport_status" = "201" ] && [ "$sport_replay_status" = "201" ] && [ "$sport_list_status" = "200" ] && [ "$sport_part_status" = "200" ] && [ -n "$sport_id" ] && \
  python3 -c "import json,sys; created,replay,listed,participation=sys.argv[1:]; c=json.loads(created); r=json.loads(replay); l=json.loads(listed); p=json.loads(participation); assert c['id']==r['id'] and len(l)==1 and l[0]['id']==c['id'] and any(x['date']==c['date'] and x['participated'] for x in p['participation'])" "$sport_body" "$sport_replay_body" "$sport_list_body" "$sport_part_body" 2>/dev/null; then
  ok "sport replay returned one activity and participation=true for its date"
else
  bad "sport activity acceptance failed (create=$sport_status replay=$sport_replay_status list=$sport_list_status participation=$sport_part_status)" "$(echo "$sport_list_body" | head -c 280)"
fi

# ---------- 13b. imported health workout ----------
step "13b. POST /api/v1/sport-activities imports a health workout once (201 then 200)"
hk_uuid="SMOKE-HK-9B3C2E1A"
hk_payload_a="{\"date\":\"$session_date\",\"sport_id\":\"running\",\"sport_name\":\"Running\",\"duration_minutes\":42,\"source\":\"apple_health\",\"external_id\":\"$hk_uuid\",\"distance_meters\":8120,\"energy_kcal\":512,\"operation_key\":\"smoke-hk-a\"}"
hk_payload_b="{\"date\":\"$session_date\",\"sport_id\":\"running\",\"sport_name\":\"Running\",\"duration_minutes\":42,\"source\":\"apple_health\",\"external_id\":\"$hk_uuid\",\"distance_meters\":8120,\"energy_kcal\":512,\"operation_key\":\"smoke-hk-b\"}"
hk_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-hk-a" -d "$hk_payload_a")
hk_body=$(cat $SMOKE_TMP/smoke.body)
hk_again_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-hk-b" -d "$hk_payload_b")
hk_again_body=$(cat $SMOKE_TMP/smoke.body)
hk_bad_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-hk-c" \
  -d "{\"date\":\"$session_date\",\"sport_id\":\"tennis\",\"sport_name\":\"Tennis\",\"duration_minutes\":30,\"external_id\":\"$hk_uuid\",\"operation_key\":\"smoke-hk-c\"}")
hk_bad_body=$(cat $SMOKE_TMP/smoke.body)
if [ "$hk_status" = "201" ] && [ "$hk_again_status" = "200" ] && [ "$hk_bad_status" = "422" ] && \
  python3 -c "import json,sys; a,b,bad,manual=[json.loads(x) for x in sys.argv[1:]]; assert a['id']==b['id'] and a['source']=='apple_health' and a['external_id']=='$hk_uuid' and a['distance_meters']==8120 and a['energy_kcal']==512 and 'avg_heart_rate_bpm' not in a; assert bad['code']=='VALIDATION_ERROR' and bad['details']['field']=='external_id'; assert manual['source']=='manual' and 'external_id' not in manual" "$hk_body" "$hk_again_body" "$hk_bad_body" "$sport_body" 2>/dev/null; then
  ok "imported workout created once, re-import returned 200 with the same id, manual rows report source=manual"
else
  bad "imported workout acceptance failed (create=$hk_status again=$hk_again_status manual_with_external_id=$hk_bad_status)" "$(echo "$hk_again_body" | head -c 280)"
fi

# ---------- 13c. health export ledger ----------
step "13c. PUT /api/v1/health-exports records a finished workout once (201, 201 replay, 200, 409, list)"
if [ -n "${workout_id:-}" ]; then
  hx_uuid="SMOKE-HK-EXPORT-1"
  hx_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/health-exports/scheduled_workout/$workout_id" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-hx-a" \
    -d "{\"source\":\"apple_health\",\"external_id\":\"$hx_uuid\",\"operation_key\":\"smoke-hx-a\"}")
  hx_body=$(cat $SMOKE_TMP/smoke.body)
  # Verbatim retry: same operation key, same body, exported_at still omitted.
  # The server defaults exported_at to now, so this only replays 201 if the
  # idempotency hash is computed from the client-sent request.
  sleep 1
  hx_replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/health-exports/scheduled_workout/$workout_id" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-hx-a" \
    -d "{\"source\":\"apple_health\",\"external_id\":\"$hx_uuid\",\"operation_key\":\"smoke-hx-a\"}")
  hx_replay_body=$(cat $SMOKE_TMP/smoke.body)
  hx_again_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/health-exports/scheduled_workout/$workout_id" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-hx-b" \
    -d "{\"source\":\"apple_health\",\"external_id\":\"$hx_uuid\",\"operation_key\":\"smoke-hx-b\"}")
  hx_again_body=$(cat $SMOKE_TMP/smoke.body)
  hx_conflict_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/health-exports/scheduled_workout/$workout_id" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-hx-c" \
    -d "{\"source\":\"apple_health\",\"external_id\":\"SMOKE-HK-EXPORT-OTHER\",\"operation_key\":\"smoke-hx-c\"}")
  hx_conflict_body=$(cat $SMOKE_TMP/smoke.body)
  hx_missing_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API/api/v1/health-exports/day_log/00000000-0000-0000-0000-00000000dead" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-hx-d" \
    -d "{\"source\":\"apple_health\",\"external_id\":\"$hx_uuid\",\"operation_key\":\"smoke-hx-d\"}")
  hx_date=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['date'])" "$hx_body" 2>/dev/null || echo "$session_date")
  hx_list_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/health-exports?from=$hx_date&to=$hx_date" "${auth[@]}")
  hx_list_body=$(cat $SMOKE_TMP/smoke.body)
  if [ "$hx_status" = "201" ] && [ "$hx_replay_status" = "201" ] && [ "$hx_again_status" = "200" ] && [ "$hx_conflict_status" = "409" ] && [ "$hx_missing_status" = "404" ] && [ "$hx_list_status" = "200" ] && \
    python3 -c "import json,sys; a,r,b,c,l=[json.loads(x) for x in sys.argv[1:]]; assert a['id']==r['id']==b['id'] and a['external_id']=='$hx_uuid' and a['workout_id']=='$workout_id'; assert r['exported_at']==a['exported_at']; assert c['code']=='HEALTH_EXPORT_CONFLICT' and c['resource']['external_id']=='$hx_uuid'; assert any(e['id']==a['id'] for e in l['health_exports'])" "$hx_body" "$hx_replay_body" "$hx_again_body" "$hx_conflict_body" "$hx_list_body" 2>/dev/null; then
    ok "export recorded once, verbatim retry replayed 201, same identity under a new key returned 200, conflicted on a different identity, listed by date"
  else
    bad "health export acceptance failed (record=$hx_status replay=$hx_replay_status again=$hx_again_status conflict=$hx_conflict_status missing=$hx_missing_status list=$hx_list_status)" "$(echo "$hx_replay_body" | head -c 280)"
  fi
else
  bad "health export acceptance skipped: no finalized scheduled workout id from step 10" ""
fi

# ---------- 13d. planned sport session ----------
step "13d. a sport unit schedules a session that one linked sport activity completes"
read -r sport_week_from sport_week_to <<EOF
$(python3 - <<'PY'
from datetime import date, timedelta
today=date.today(); monday=today+timedelta(days=(7-today.weekday())%7)+timedelta(days=14)
print(monday.isoformat(), (monday+timedelta(days=6)).isoformat())
PY
)
EOF
sport_program_op="smoke-sport-program-v1"
sport_program_payload="{\"name\":\"Smoke mixed week\",\"primary_goal\":\"strength\",\"roadmap\":{},\"operation_key\":\"$sport_program_op\",\"workouts\":[{\"name\":\"Smoke lift\",\"sequence_position\":1,\"exercises\":[{\"name\":\"Air Squat\",\"category\":\"legs\",\"modality\":\"strength\",\"exercise_order\":1,\"target_sets\":2,\"target_reps\":10}]},{\"kind\":\"sport\",\"name\":\"Smoke ride\",\"sequence_position\":2,\"sport\":{\"sport_id\":\"cycling\",\"sport_name\":\"Cycling\",\"target_duration_minutes\":90,\"target_distance_meters\":40000}}]}"
sport_program_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/programs" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $sport_program_op" -d "$sport_program_payload")
sport_program_body=$(cat $SMOKE_TMP/smoke.body)
sport_program_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$sport_program_body" 2>/dev/null || true)
sport_program_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$sport_program_body" 2>/dev/null || true)
sport_unit_ok=$(python3 -c "import json,sys; w=json.loads(sys.argv[1])['workouts']; assert w[0]['kind']=='exercises' and 'sport' not in w[0]; assert w[1]['kind']=='sport' and w[1]['sport']['sport_id']=='cycling' and w[1]['sport']['target_distance_meters']==40000 and w[1]['exercises']==[]; print('yes')" "$sport_program_body" 2>/dev/null || echo no)
sport_bad_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/programs" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-sport-program-bad" \
  -d "{\"name\":\"Bad\",\"primary_goal\":\"strength\",\"roadmap\":{},\"operation_key\":\"smoke-sport-program-bad\",\"workouts\":[{\"kind\":\"sport\",\"name\":\"Spike\",\"sequence_position\":1,\"sport\":{\"sport_id\":\"volleyball\",\"sport_name\":\"Volleyball\",\"target_duration_minutes\":60,\"target_distance_meters\":5000}}]}")
sport_bad_body=$(cat $SMOKE_TMP/smoke.body)
# The list carries full programs: the app's Plan screen reads `workouts` from it,
# and a null there crashed the first hosted build.
programs_list_ok=$(curl -s "$API/api/v1/programs" "${auth[@]}" | python3 -c "
import json,sys
programs=json.load(sys.stdin)['programs']
mine=[p for p in programs if p['id']==sys.argv[1]]
assert mine and all(isinstance(p.get('workouts'), list) for p in programs)
assert len(mine[0]['workouts'])==2 and mine[0]['workouts'][0]['exercises']
print('yes')" "$sport_program_id" 2>/dev/null || true)
if [ "$programs_list_ok" = "yes" ]; then
  ok "GET /programs lists each program with its workouts (never null)"
else
  bad "GET /programs did not return workouts for every program" "$(curl -s "$API/api/v1/programs" "${auth[@]}" | head -c 280)"
fi
if [ "$sport_program_status" = "201" ] && [ "$sport_unit_ok" = "yes" ] && [ "$sport_bad_status" = "422" ] && [ -n "$sport_program_id" ]; then
  sport_materialize_op="smoke-sport-materialize-v1"
  sm_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/schedule/materialize" \
    "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $sport_materialize_op" \
    -d "{\"program_id\":\"$sport_program_id\",\"from\":\"$sport_week_from\",\"to\":\"$sport_week_to\",\"operation_key\":\"$sport_materialize_op\",\"expected_revision\":$sport_program_revision}")
  sm_body=$(cat $SMOKE_TMP/smoke.body)
  sport_session_id=$(python3 -c "import json,sys; rows=[w for w in json.loads(sys.argv[1])['scheduled_workouts'] if w['kind']=='sport']; assert rows and rows[0]['status']=='planned' and rows[0]['required_sets']==[] and rows[0]['sport']['sport_id']=='cycling' and 'sport_activity_id' not in rows[0]['sport']; print(rows[0]['id'])" "$sm_body" 2>/dev/null || true)
  sport_session_revision=$(python3 -c "import json,sys; print([w for w in json.loads(sys.argv[1])['scheduled_workouts'] if w['kind']=='sport'][0]['revision'])" "$sm_body" 2>/dev/null || true)
  if [ "$sm_status" != "201" ] || [ -z "$sport_session_id" ]; then
    bad "sport unit did not materialize as a planned sport session (status=$sm_status)" "$(echo "$sm_body" | head -c 280)"
  else
    # The session date is in the future, so record it as performed today (performed date may differ).
    record_op="smoke-sport-record-v1"
    record_payload="{\"date\":\"$session_date\",\"sport_id\":\"cycling\",\"sport_name\":\"Cycling\",\"duration_minutes\":95,\"distance_meters\":42000,\"perceived_effort\":7,\"operation_key\":\"$record_op\",\"scheduled_workout_id\":\"$sport_session_id\"}"
    record_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities" \
      "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $record_op" -d "$record_payload")
    record_body=$(cat $SMOKE_TMP/smoke.body)
    record_replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities" \
      "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $record_op" -d "$record_payload")
    record_replay_body=$(cat $SMOKE_TMP/smoke.body)
    record_again_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities" \
      "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-sport-record-v2" \
      -d "{\"date\":\"$session_date\",\"sport_id\":\"cycling\",\"sport_name\":\"Cycling\",\"duration_minutes\":60,\"operation_key\":\"smoke-sport-record-v2\",\"scheduled_workout_id\":\"$sport_session_id\"}")
    record_again_body=$(cat $SMOKE_TMP/smoke.body)
    sport_sched_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/schedule?from=$sport_week_from&to=$sport_week_to" "${auth[@]}")
    sport_sched_body=$(cat $SMOKE_TMP/smoke.body)
    sport_extra_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/scheduled-workouts/$sport_session_id/extra-sets" \
      "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-sport-extra" \
      -d "{\"operation_key\":\"smoke-sport-extra\",\"expected_revision\":$((sport_session_revision+1)),\"exercise_id\":null,\"exercise_name\":\"Push-Up\",\"exercise_category\":\"push\",\"exercise_modality\":\"strength\",\"set_index\":1,\"actual_reps\":10,\"completed\":true}")
    sport_extra_body=$(cat $SMOKE_TMP/smoke.body)
    if [ "$record_status" = "201" ] && [ "$record_replay_status" = "201" ] && [ "$record_again_status" = "409" ] && [ "$sport_sched_status" = "200" ] && [ "$sport_extra_status" = "422" ] && \
      python3 -c "import json,sys; a,r,c,s,e=[json.loads(x) for x in sys.argv[1:]]; sid='$sport_session_id'; assert a['id']==r['id'] and a['scheduled_workout_id']==sid and a['distance_meters']==42000 and a['perceived_effort']==7; assert c['code']=='SPORT_SESSION_CONFLICT' and c['details']['status']=='completed' and c['resource']['id']==sid; row=[w for w in s['scheduled_workouts'] if w['id']==sid][0]; assert row['status']=='completed' and row['sport']['sport_activity_id']==a['id'] and row['sport']['performed_date']==a['date'] and row['required_sets']==[]; assert e['code']=='VALIDATION_ERROR' and e['details']['field']=='kind'" "$record_body" "$record_replay_body" "$record_again_body" "$sport_sched_body" "$sport_extra_body" 2>/dev/null; then
      ok "sport session planned, completed once by a linked activity, replayed, conflicted on a second record, and refused an extra set"
      # 13e. contract 1.3.0: unlink reopens the future session; linking the same activity back completes it again.
      record_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$record_body" 2>/dev/null || true)
      done_revision=$(python3 -c "import json,sys; print([w for w in json.loads(sys.argv[1])['scheduled_workouts'] if w['id']=='$sport_session_id'][0]['revision'])" "$sport_sched_body" 2>/dev/null || true)
      unlink_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities/$record_id/unlink" \
        "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-sport-unlink" \
        -d "{\"expected_revision\":$done_revision,\"operation_key\":\"smoke-sport-unlink\"}")
      unlink_body=$(cat $SMOKE_TMP/smoke.body)
      reopened_revision=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['scheduled_workout']['revision'])" "$unlink_body" 2>/dev/null || echo 0)
      unlink_again_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities/$record_id/unlink" \
        "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-sport-unlink-2" \
        -d "{\"expected_revision\":$reopened_revision,\"operation_key\":\"smoke-sport-unlink-2\"}")
      unlink_again_body=$(cat $SMOKE_TMP/smoke.body)
      relink_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/sport-activities/$record_id/link" \
        "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-sport-link" \
        -d "{\"scheduled_workout_id\":\"$sport_session_id\",\"expected_revision\":$reopened_revision,\"operation_key\":\"smoke-sport-link\"}")
      relink_body=$(cat $SMOKE_TMP/smoke.body)
      if [ "$unlink_status" = "200" ] && [ "$unlink_again_status" = "409" ] && [ "$relink_status" = "200" ] && \
        python3 -c "import json,sys; u,a,l=[json.loads(x) for x in sys.argv[1:]]; sid='$sport_session_id'; assert 'scheduled_workout_id' not in u['sport_activity'] and u['scheduled_workout']['status']=='planned' and u['scheduled_workout'].get('finalized_at') is None and 'sport_activity_id' not in u['scheduled_workout']['sport']; assert a['code']=='SPORT_SESSION_CONFLICT' and a['details']['reason']=='not_linked'; assert l['sport_activity']['scheduled_workout_id']==sid and l['scheduled_workout']['status']=='completed' and l['scheduled_workout']['sport']['sport_activity_id']==l['sport_activity']['id']" "$unlink_body" "$unlink_again_body" "$relink_body" 2>/dev/null; then
        ok "unlink reopened the session, a second unlink conflicted with not_linked, and link-existing completed it again"
      else
        bad "sport session link repair failed (unlink=$unlink_status again=$unlink_again_status relink=$relink_status)" "$(echo "$unlink_body $unlink_again_body $relink_body" | head -c 320)"
      fi
    else
      bad "planned sport session acceptance failed (record=$record_status replay=$record_replay_status again=$record_again_status schedule=$sport_sched_status extra=$sport_extra_status)" "$(echo "$record_again_body $sport_extra_body" | head -c 320)"
    fi
  fi
else
  bad "sport unit program acceptance failed (create=$sport_program_status units=$sport_unit_ok distance-on-volleyball=$sport_bad_status)" "$(echo "$sport_program_body $sport_bad_body" | head -c 320)"
fi

# ---------- 13e2. log a sport from an Apple Health session ----------
step "13e2. Sport from Health: import 201, log with it 201 hides the import, re-import 200 is the log, taken 409, detach 200, delete 204 then 404"
hs_day=$(python3 -c "from datetime import datetime,timezone,timedelta; print((datetime.now(timezone.utc).date()-timedelta(days=40)).isoformat())")
hs_call() { # method path key body
  curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X "$1" "$API/api/v1/sport-activities$2" "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $3" ${4:+-d "$4"}
}
hs_import="{\"date\":\"$hs_day\",\"sport_id\":\"volleyball\",\"sport_name\":\"Volleyball\",\"duration_minutes\":92,\"source\":\"apple_health\",\"external_id\":\"smoke-hk-1\",\"operation_key\":\"hk:smoke-hk-1\"}"
hs_sessions='[{"source":"apple_health","external_id":"smoke-hk-1"}]'
hs_log() { echo "{\"date\":\"$hs_day\",\"sport_id\":\"volleyball\",\"sport_name\":\"Volleyball\",\"duration_minutes\":92,\"started_at\":\"${hs_day}T18:30:00Z\",\"health_sessions\":$hs_sessions,\"operation_key\":\"$1\"}"; }
hs_import_status=$(hs_call POST "" "hk:smoke-hk-1" "$hs_import"); hs_import_body=$(cat $SMOKE_TMP/smoke.body)
hs_log_status=$(hs_call POST "" "smoke-hs-1" "$(hs_log smoke-hs-1)"); hs_log_body=$(cat $SMOKE_TMP/smoke.body)
hs_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$hs_log_body" 2>/dev/null || true)
hs_again_status=$(hs_call POST "" "hk:smoke-hk-1" "$hs_import"); hs_again_body=$(cat $SMOKE_TMP/smoke.body)
hs_taken_status=$(hs_call POST "" "smoke-hs-2" "$(hs_log smoke-hs-2)"); hs_taken_body=$(cat $SMOKE_TMP/smoke.body)
hs_list_status=$(hs_call GET "?from=$hs_day&to=$hs_day" "unused"); hs_list_body=$(cat $SMOKE_TMP/smoke.body)
hs_detach_status=$(hs_call PUT "/$hs_id/health-sessions" "unused" '{"health_sessions":[]}'); hs_detach_body=$(cat $SMOKE_TMP/smoke.body)
hs_delete_status=$(hs_call DELETE "/$hs_id" "unused")
hs_gone_status=$(hs_call DELETE "/$hs_id" "unused")
if [ "$hs_import_status/$hs_log_status/$hs_again_status/$hs_taken_status/$hs_list_status/$hs_detach_status/$hs_delete_status/$hs_gone_status" = "201/201/200/409/200/200/204/404" ] && \
  python3 -c "import json,sys; i,l,a,t,r,d=[json.loads(x) for x in sys.argv[1:]]; assert i['health_sessions']==[] and l['health_sessions']==json.loads('$hs_sessions') and l['started_at']=='${hs_day}T18:30:00Z' and a['id']==l['id']; assert t['code']=='HEALTH_SESSION_CONFLICT' and t['details']['reason']=='session_attached' and t['resource']['id']==l['id']; assert [x['id'] for x in r]==[l['id']] and d['health_sessions']==[]" "$hs_import_body" "$hs_log_body" "$hs_again_body" "$hs_taken_body" "$hs_list_body" "$hs_detach_body" 2>/dev/null; then
  ok "a log took an Apple Health session, stood for its import, and was deleted"
else
  bad "sport from Health failed (import=$hs_import_status log=$hs_log_status again=$hs_again_status taken=$hs_taken_status list=$hs_list_status detach=$hs_detach_status delete=$hs_delete_status gone=$hs_gone_status)" "$(echo "$hs_log_body $hs_taken_body $hs_list_body" | head -c 320)"
fi

# ---------- 13f. nutrition days and target ----------
step "13f. Nutrition: target 201/200, day 201/replay/Health-ignored, Health day 201 → manual takeover → ignored, clear 204, range, future 422"
nu_yesterday=$(python3 -c "from datetime import datetime,timezone,timedelta; print((datetime.now(timezone.utc).date()-timedelta(days=1)).isoformat())")
nu_before=$(python3 -c "from datetime import datetime,timezone,timedelta; print((datetime.now(timezone.utc).date()-timedelta(days=2)).isoformat())")
nu_tomorrow=$(python3 -c "from datetime import datetime,timezone,timedelta; print((datetime.now(timezone.utc).date()+timedelta(days=1)).isoformat())")
nu_today=$(python3 -c "from datetime import datetime,timezone; print(datetime.now(timezone.utc).date().isoformat())")
nu_put() { curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X PUT "$API$1" "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $2" -d "$3"; }
nt_status=$(nu_put "/api/v1/nutrition/target" "smoke-nt-a" "{\"protein_g\":150,\"energy_kcal\":2200,\"expected_revision\":0,\"operation_key\":\"smoke-nt-a\"}")
nt_body=$(cat $SMOKE_TMP/smoke.body)
nt_rev=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['revision'])" "$nt_body" 2>/dev/null || echo 0)
nt_same_status=$(nu_put "/api/v1/nutrition/target" "smoke-nt-b" "{\"protein_g\":150,\"energy_kcal\":2200,\"expected_revision\":$nt_rev,\"operation_key\":\"smoke-nt-b\"}")
nt_same_body=$(cat $SMOKE_TMP/smoke.body)
nt_get_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/nutrition/target" "${auth[@]}")
nt_get_body=$(cat $SMOKE_TMP/smoke.body)
nd_status=$(nu_put "/api/v1/nutrition/days/$nu_yesterday" "smoke-nd-a" "{\"protein_g\":162.5,\"energy_kcal\":2150,\"expected_revision\":0,\"operation_key\":\"smoke-nd-a\"}")
nd_body=$(cat $SMOKE_TMP/smoke.body)
nd_replay_status=$(nu_put "/api/v1/nutrition/days/$nu_yesterday" "smoke-nd-a" "{\"protein_g\":162.5,\"energy_kcal\":2150,\"expected_revision\":0,\"operation_key\":\"smoke-nd-a\"}")
nd_replay_body=$(cat $SMOKE_TMP/smoke.body)
nd_stale_status=$(nu_put "/api/v1/nutrition/days/$nu_yesterday" "smoke-nd-stale" "{\"protein_g\":1,\"expected_revision\":0,\"operation_key\":\"smoke-nd-stale\"}")
nd_stale_body=$(cat $SMOKE_TMP/smoke.body)
nd_hk_over_manual_status=$(nu_put "/api/v1/nutrition/days/$nu_yesterday" "smoke-nd-hk1" "{\"source\":\"apple_health\",\"protein_g\":99,\"operation_key\":\"smoke-nd-hk1\"}")
nd_hk_over_manual_body=$(cat $SMOKE_TMP/smoke.body)
nd_hk_status=$(nu_put "/api/v1/nutrition/days/$nu_before" "smoke-nd-hk2" "{\"source\":\"apple_health\",\"protein_g\":120,\"carbs_g\":200.5,\"operation_key\":\"smoke-nd-hk2\"}")
nd_hk_body=$(cat $SMOKE_TMP/smoke.body)
nd_hk_replace_status=$(nu_put "/api/v1/nutrition/days/$nu_before" "smoke-nd-hk2b" "{\"source\":\"apple_health\",\"protein_g\":125,\"operation_key\":\"smoke-nd-hk2b\"}")
nd_hk_replace_body=$(cat $SMOKE_TMP/smoke.body)
nd_takeover_status=$(nu_put "/api/v1/nutrition/days/$nu_before" "smoke-nd-m2" "{\"protein_g\":130,\"expected_revision\":2,\"operation_key\":\"smoke-nd-m2\"}")
nd_takeover_body=$(cat $SMOKE_TMP/smoke.body)
nd_hk_again_status=$(nu_put "/api/v1/nutrition/days/$nu_before" "smoke-nd-hk3" "{\"source\":\"apple_health\",\"protein_g\":121,\"operation_key\":\"smoke-nd-hk3\"}")
nd_hk_again_body=$(cat $SMOKE_TMP/smoke.body)
nd_clear_status=$(nu_put "/api/v1/nutrition/days/$nu_yesterday" "smoke-nd-clear" "{\"expected_revision\":1,\"operation_key\":\"smoke-nd-clear\"}")
nd_clear_replay_status=$(nu_put "/api/v1/nutrition/days/$nu_yesterday" "smoke-nd-clear" "{\"expected_revision\":1,\"operation_key\":\"smoke-nd-clear\"}")
nd_clear_none_status=$(nu_put "/api/v1/nutrition/days/$nu_yesterday" "smoke-nd-clear2" "{\"expected_revision\":0,\"operation_key\":\"smoke-nd-clear2\"}")
nd_gone_status=$(nu_put "/api/v1/nutrition/days/$nu_yesterday" "smoke-nd-gone" "{\"protein_g\":5,\"expected_revision\":1,\"operation_key\":\"smoke-nd-gone\"}")
nd_gone_body=$(cat $SMOKE_TMP/smoke.body)
# An older target is inserted while the revision is checked against the current (today's) target.
nt_old_status=$(nu_put "/api/v1/nutrition/target" "smoke-nt-old" "{\"effective_from\":\"$nu_before\",\"protein_g\":140,\"expected_revision\":1,\"operation_key\":\"smoke-nt-old\"}")
nt_old_body=$(cat $SMOKE_TMP/smoke.body)
nd_range_old_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/nutrition/days?from=$nu_yesterday&to=$nu_yesterday" "${auth[@]}")
nd_range_old_body=$(cat $SMOKE_TMP/smoke.body)
nd_range_today_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/nutrition/days?from=$nu_today&to=$nu_today" "${auth[@]}")
nd_range_today_body=$(cat $SMOKE_TMP/smoke.body)
nd_range_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/nutrition/days?from=$nu_before&to=$nu_today" "${auth[@]}")
nd_range_body=$(cat $SMOKE_TMP/smoke.body)
nd_future_status=$(nu_put "/api/v1/nutrition/days/$nu_tomorrow" "smoke-nd-future" "{\"protein_g\":1,\"expected_revision\":0,\"operation_key\":\"smoke-nd-future\"}")
if [ "$nt_status" = "201" ] && [ "$nt_same_status" = "200" ] && [ "$nt_get_status" = "200" ] && \
   [ "$nd_status" = "201" ] && [ "$nd_replay_status" = "201" ] && [ "$nd_stale_status" = "409" ] && [ "$nd_hk_over_manual_status" = "200" ] && \
   [ "$nd_hk_status" = "201" ] && [ "$nd_takeover_status" = "200" ] && [ "$nd_hk_again_status" = "200" ] && [ "$nd_clear_status" = "204" ] && \
   [ "$nd_range_status" = "200" ] && [ "$nd_future_status" = "422" ] && \
   [ "$nd_hk_replace_status" = "200" ] && [ "$nd_clear_replay_status" = "204" ] && [ "$nd_clear_none_status" = "204" ] && [ "$nd_gone_status" = "409" ] && \
   [ "$nt_old_status" = "201" ] && [ "$nd_range_old_status" = "200" ] && [ "$nd_range_today_status" = "200" ] && \
   python3 -c "
import json,sys
t,ts,tg,d,dr,st,hm,hk,tk,ha,rg,hr,gn,to,ro,rt=[json.loads(x) for x in sys.argv[1:]]
assert hr['id']==hk['id'] and hr['source']=='apple_health' and hr['protein_g']==125 and hr['revision']==2 and 'carbs_g' not in hr
assert gn['code']=='REVISION_CONFLICT' and gn['details']['actual_revision']==0 and 'resource' not in gn
assert to['effective_from']=='$nu_before' and to['protein_g']==140 and to['revision']==1 and to['id']!=t['id']
assert ro['days']==[] and [x['id'] for x in ro['targets']]==[to['id']]
assert [x['id'] for x in rt['targets']]==[t['id']]
assert t['protein_g']==150 and t['energy_kcal']==2200 and t['carbs_g'] is None and t['revision']==1
assert ts['id']==t['id'] and ts['revision']==1 and tg['id']==t['id']
assert d['protein_g']==162.5 and d['energy_kcal']==2150 and d['source']=='manual' and d['revision']==1 and 'carbs_g' not in d
assert dr['id']==d['id'] and dr['logged_at']==d['logged_at']
assert st['code']=='REVISION_CONFLICT' and st['details']['actual_revision']==1 and st['resource']['id']==d['id']
assert hm['id']==d['id'] and hm['protein_g']==162.5 and hm['source']=='manual'
assert hk['source']=='apple_health' and hk['protein_g']==120 and hk['carbs_g']==200.5 and hk['revision']==1
assert tk['id']==hk['id'] and tk['source']=='manual' and tk['protein_g']==130 and tk['revision']==3 and 'carbs_g' not in tk
assert ha['id']==hk['id'] and ha['protein_g']==130 and ha['source']=='manual'
assert [x['date'] for x in rg['days']]==['$nu_before'] and [x['id'] for x in rg['targets']]==[to['id'],t['id']]
" "$nt_body" "$nt_same_body" "$nt_get_body" "$nd_body" "$nd_replay_body" "$nd_stale_body" "$nd_hk_over_manual_body" "$nd_hk_body" "$nd_takeover_body" "$nd_hk_again_body" "$nd_range_body" "$nd_hk_replace_body" "$nd_gone_body" "$nt_old_body" "$nd_range_old_body" "$nd_range_today_body" 2>/dev/null; then
  ok "nutrition target saved, unchanged, read back, and an older target inserted under the current revision; day created, replayed, stale-conflicted, protected from a Health import; Health day replaced by Health, taken over by the athlete, then protected; cleared 204 (replay and no-row too), gone-row conflict omits resource; ranges carry the target in effect and never duplicate; future date rejected"
else
  bad "nutrition acceptance failed (target=$nt_status same=$nt_same_status get=$nt_get_status day=$nd_status replay=$nd_replay_status stale=$nd_stale_status hk_over_manual=$nd_hk_over_manual_status hk=$nd_hk_status hk_replace=$nd_hk_replace_status takeover=$nd_takeover_status hk_again=$nd_hk_again_status clear=$nd_clear_status clear_replay=$nd_clear_replay_status clear_none=$nd_clear_none_status gone=$nd_gone_status old_target=$nt_old_status range=$nd_range_status range_old=$nd_range_old_status range_today=$nd_range_today_status future=$nd_future_status)" "$(echo "$nd_range_old_body $nd_gone_body" | head -c 400)"
fi

# ---------- 13g. food logging ----------
step "13g. Food logging: private food 201 → barcode → entry 201 (replay) → day source foods → typed PUT 409 → Health ignored → update/stale → recents → delete → emptied day reads null"
fl_put() { curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X "$1" "$API$2" "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $3" -d "$4"; }
fl_get() { curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API$1" "${auth[@]}"; }
fl_del() { curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X DELETE "$API$1" "${auth[@]}" -H "Idempotency-Key: $2"; }
fl_today=$(python3 -c "from datetime import datetime,timezone; print(datetime.now(timezone.utc).date().isoformat())")
fl_food_status=$(fl_put POST "/api/v1/nutrition/foods" "smoke-uf-a" '{"name":"Smoke whey","brand":"Smoke","barcode":"096619123452","serving":{"label":"1 scoop","grams":30},"energy_kcal":120,"protein_g":24,"carbs_g":3,"fat_g":1.5,"operation_key":"smoke-uf-a"}')
fl_food_body=$(cat $SMOKE_TMP/smoke.body)
fl_food_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$fl_food_body" 2>/dev/null || echo none)
fl_bad_code_status=$(fl_get "/api/v1/nutrition/foods/barcode/096619123456")
fl_barcode_status=$(fl_get "/api/v1/nutrition/foods/barcode/0%2096619%2012345%202")
fl_barcode_body=$(cat $SMOKE_TMP/smoke.body)
fl_search_status=$(fl_get "/api/v1/nutrition/foods/search?q=smoke%20whey")
fl_search_body=$(cat $SMOKE_TMP/smoke.body)
fl_short_q_status=$(fl_get "/api/v1/nutrition/foods/search?q=s")
fl_entry_status=$(fl_put POST "/api/v1/nutrition/days/$fl_today/entries" "smoke-fe-a" "{\"food\":{\"id\":\"$fl_food_id\"},\"serving\":{\"label\":\"1 scoop\",\"grams\":30},\"amount\":2,\"operation_key\":\"smoke-fe-a\"}")
fl_entry_body=$(cat $SMOKE_TMP/smoke.body)
fl_entry_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['entry']['id'])" "$fl_entry_body" 2>/dev/null || echo none)
fl_replay_status=$(fl_put POST "/api/v1/nutrition/days/$fl_today/entries" "smoke-fe-a" "{\"food\":{\"id\":\"$fl_food_id\"},\"serving\":{\"label\":\"1 scoop\",\"grams\":30},\"amount\":2,\"operation_key\":\"smoke-fe-a\"}")
fl_replay_body=$(cat $SMOKE_TMP/smoke.body)
fl_mismatch_status=$(fl_put POST "/api/v1/nutrition/days/$fl_today/entries" "smoke-fe-a" "{\"food\":{\"id\":\"$fl_food_id\"},\"serving\":{\"label\":\"1 scoop\",\"grams\":30},\"amount\":3,\"operation_key\":\"smoke-fe-a\"}")
fl_quick_status=$(fl_put POST "/api/v1/nutrition/days/$fl_today/entries" "smoke-fe-q" '{"quick_add":{"protein_g":10.5,"energy_kcal":50},"operation_key":"smoke-fe-q"}')
fl_quick_body=$(cat $SMOKE_TMP/smoke.body)
fl_quick_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['entry']['id'])" "$fl_quick_body" 2>/dev/null || echo none)
fl_typed_status=$(fl_put PUT "/api/v1/nutrition/days/$fl_today" "smoke-fe-typed" '{"protein_g":1,"expected_revision":2,"operation_key":"smoke-fe-typed"}')
fl_typed_body=$(cat $SMOKE_TMP/smoke.body)
fl_health_status=$(fl_put PUT "/api/v1/nutrition/days/$fl_today" "smoke-fe-hk" '{"source":"apple_health","protein_g":99,"operation_key":"smoke-fe-hk"}')
fl_health_body=$(cat $SMOKE_TMP/smoke.body)
fl_update_status=$(fl_put PUT "/api/v1/nutrition/entries/$fl_entry_id" "smoke-fe-u" '{"serving":{"label":"1 scoop","grams":30},"amount":1,"expected_revision":1,"operation_key":"smoke-fe-u"}')
fl_update_body=$(cat $SMOKE_TMP/smoke.body)
fl_stale_status=$(fl_put PUT "/api/v1/nutrition/entries/$fl_entry_id" "smoke-fe-s" '{"serving":{"label":"1 scoop","grams":30},"amount":1,"expected_revision":1,"operation_key":"smoke-fe-s"}')
fl_stale_body=$(cat $SMOKE_TMP/smoke.body)
fl_list_status=$(fl_get "/api/v1/nutrition/days/$fl_today/entries")
fl_list_body=$(cat $SMOKE_TMP/smoke.body)
fl_recent_status=$(fl_get "/api/v1/nutrition/foods/recent")
fl_recent_body=$(cat $SMOKE_TMP/smoke.body)
fl_del_quick_status=$(fl_del "/api/v1/nutrition/entries/$fl_quick_id?expected_revision=1" "smoke-fe-dq")
fl_del_quick_body=$(cat $SMOKE_TMP/smoke.body)
fl_del_status=$(fl_del "/api/v1/nutrition/entries/$fl_entry_id?expected_revision=2" "smoke-fe-d")
fl_del_body=$(cat $SMOKE_TMP/smoke.body)
fl_archive_status=$(fl_del "/api/v1/nutrition/foods/$fl_food_id?expected_revision=1" "smoke-uf-d")
fl_after_archive_status=$(fl_get "/api/v1/nutrition/foods/barcode/096619123452")
fl_unknown_food_status=$(fl_put PUT "/api/v1/nutrition/foods/00000000-0000-0000-0000-000000000000" "smoke-uf-x" '{"name":"x","serving":{"label":"1","grams":1},"energy_kcal":1,"protein_g":1,"carbs_g":1,"fat_g":1,"expected_revision":1,"operation_key":"smoke-uf-x"}')
fl_after_delete_status=$(fl_get "/api/v1/nutrition/days/$fl_today/entries")
fl_after_delete_body=$(cat $SMOKE_TMP/smoke.body)
if [ "$fl_food_status" = "201" ] && [ "$fl_bad_code_status" = "422" ] && [ "$fl_barcode_status" = "200" ] && [ "$fl_search_status" = "200" ] && [ "$fl_short_q_status" = "422" ] && \
   [ "$fl_entry_status" = "201" ] && [ "$fl_replay_status" = "201" ] && [ "$fl_mismatch_status" = "409" ] && [ "$fl_quick_status" = "201" ] && \
   [ "$fl_typed_status" = "409" ] && [ "$fl_health_status" = "200" ] && [ "$fl_update_status" = "200" ] && [ "$fl_stale_status" = "409" ] && \
   [ "$fl_list_status" = "200" ] && [ "$fl_recent_status" = "200" ] && [ "$fl_del_quick_status" = "200" ] && [ "$fl_del_status" = "200" ] && \
   [ "$fl_archive_status" = "204" ] && [ "$fl_after_archive_status" = "404" ] && [ "$fl_unknown_food_status" = "404" ] && [ "$fl_after_delete_status" = "200" ] && \
   python3 -c "
import json,sys
food,bc,sr,en,rp,qk,ty,hk,up,st,ls,rc,dq,dl,ol=[json.loads(x) for x in sys.argv[1:]]
assert food['source']=='own' and food['barcode']=='0096619123452' and food['revision']==1 and food['per_100g']=={'energy_kcal':400,'protein_g':80,'carbs_g':10,'fat_g':5}
assert [s['grams'] for s in food['servings']]==[30,100]
assert bc['id']==food['id'], 'own food wins the barcode chain'
assert any(f['id']==food['id'] for f in sr['foods']) and sr['foods'][0]['id']==food['id']
assert en['converted']==[] and en['entry']['kind']=='food' and en['entry']['energy_kcal']==240 and en['entry']['protein_g']==48 and en['entry']['amount']==2
assert en['day']['source']=='foods' and en['day']['protein_g']==48 and en['day']['energy_kcal']==240 and en['day']['revision']==1
assert rp['entry']['id']==en['entry']['id'] and rp['day']['revision']==1, 'verbatim replay returns the original body'
assert qk['day']['protein_g']==58.5 and qk['day']['energy_kcal']==290 and qk['day']['revision']==2
assert ty['code']=='DAY_HAS_FOOD_ENTRIES' and ty['resource']['source']=='foods'
assert hk['source']=='foods' and hk['protein_g']==58.5, 'Health save ignored over a foods day'
assert up['entry']['revision']==2 and up['entry']['protein_g']==24 and up['day']['protein_g']==34.5 and up['day']['revision']==3
assert st['code']=='REVISION_CONFLICT' and st['details']['actual_revision']==2 and st['resource']['id']==en['entry']['id']
assert [e['kind'] for e in ls['entries']]==['food','quick_add'] and ls['day']['protein_g']==34.5
assert len(rc['foods'])==1 and rc['foods'][0]['food']['id']==food['id'] and rc['foods'][0]['last_amount']==1 and rc['foods'][0]['times_logged']==1
assert dq['day']['protein_g']==24 and dq['day']['revision']==4
assert dl['day'] is None, 'removing the last entry removes the day'
assert ol['day'] is None and ol['entries']==[], 'day and entries gone after the last delete'
" "$fl_food_body" "$fl_barcode_body" "$fl_search_body" "$fl_entry_body" "$fl_replay_body" "$fl_quick_body" "$fl_typed_body" "$fl_health_body" "$fl_update_body" "$fl_stale_body" "$fl_list_body" "$fl_recent_body" "$fl_del_quick_body" "$fl_del_body" "$fl_after_delete_body" 2>/dev/null; then
  ok "food logging: private food created and found first by barcode and search; bad check digit and short query rejected; entry created with snapshot and day source foods, replayed verbatim, mismatched key conflicted; quick add summed; typed PUT refused with DAY_HAS_FOOD_ENTRIES; Health save ignored; update recomputed and bumped the day; stale revision conflicted with the entry; recents listed the food; deletes recomputed and removed the day; archive hid the food; unknown food id is the shared 404; the emptied day reads back as null"
else
  bad "food logging acceptance failed (food=$fl_food_status bad_code=$fl_bad_code_status barcode=$fl_barcode_status search=$fl_search_status short_q=$fl_short_q_status entry=$fl_entry_status replay=$fl_replay_status mismatch=$fl_mismatch_status quick=$fl_quick_status typed=$fl_typed_status health=$fl_health_status update=$fl_update_status stale=$fl_stale_status list=$fl_list_status recent=$fl_recent_status del_quick=$fl_del_quick_status del=$fl_del_status archive=$fl_archive_status after_archive=$fl_after_archive_status unknown_food=$fl_unknown_food_status after_delete=$fl_after_delete_status)" "$(echo "$fl_entry_body $fl_typed_body" | head -c 500)"
fi

# ---------- 13h. program generation (rules engine; no provider key in the smoke stack) ----------
step "13h. GET /api/v1/program-generation reports the rules provider; POST builds a deterministic draft; variant differs; too constrained answers 422 avoid"
pg_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/program-generation" "${auth[@]}")
pg_body=$(cat $SMOKE_TMP/smoke.body)
pg_post_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/program-generation" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"request":"no deadlifts","avoid":["hinge"]}')
pg_post_body=$(cat $SMOKE_TMP/smoke.body)
pg_again_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/program-generation" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"request":"no deadlifts","avoid":["hinge"]}')
pg_again_body=$(cat $SMOKE_TMP/smoke.body)
pg_variant_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/program-generation" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"avoid":["hinge"],"variant":1}')
pg_variant_body=$(cat $SMOKE_TMP/smoke.body)
pg_bad_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/program-generation" \
  "${auth[@]}" -H "Content-Type: application/json" -d '{"focus":"sideways"}')
pg_bad_body=$(cat $SMOKE_TMP/smoke.body)
pg_started=$(date +%s%N)
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -s -o /dev/null -X POST "$API/api/v1/program-generation" "${auth[@]}" -H "Content-Type: application/json" -d '{}'
done
pg_avg_ms=$(( ( $(date +%s%N) - pg_started ) / 10000000 ))
if [ "$pg_status" = "200" ] && [ "$pg_post_status" = "200" ] && [ "$pg_again_status" = "200" ] && [ "$pg_variant_status" = "200" ] && [ "$pg_bad_status" = "422" ] && \
  python3 -c "
import json,sys
s,p,a,v,b=[json.loads(x) for x in sys.argv[1:]]
assert s['enabled'] is True and s['provider']=='rules' and s['remaining_today']==s['limit']
assert p['provider']=='rules' and p['avoid']==['hinge'] and p['request']=='no deadlifts'
assert 1 <= len(p['draft']['workouts']) <= 6 and all(3 <= len(w['exercises']) <= 8 for w in p['draft']['workouts'])
assert all('Deadlift' not in e['name'] for w in p['draft']['workouts'] for e in w['exercises'])
assert p['draft']==a['draft'] and p['rationale']==a['rationale']
assert v['draft']!=p['draft']
assert b['code']=='VALIDATION_ERROR' and b['details']['field']=='focus'
" "$pg_body" "$pg_post_body" "$pg_again_body" "$pg_variant_body" "$pg_bad_body" 2>/dev/null && [ "$pg_avg_ms" -lt 200 ]; then
  ok "rules provider: deterministic draft, variant differs, 422 on a bad focus, average ${pg_avg_ms} ms over 10 builds"
else
  bad "program generation acceptance failed (status=$pg_status post=$pg_post_status again=$pg_again_status variant=$pg_variant_status bad=$pg_bad_status avg_ms=$pg_avg_ms)" "$(echo "$pg_body $pg_post_body" | head -c 400)"
fi

# ---------- 13i. deleting past workouts ----------
step "13i. DELETE a past day log and a finished scheduled workout returns 204, then 404"
log_delete_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X DELETE "$API/api/v1/logs/$log_date" "${auth[@]}")
log_gone_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/logs/$log_date" "${auth[@]}")
log_again_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X DELETE "$API/api/v1/logs/$log_date" "${auth[@]}")
workout_delete_status=skipped
workout_again_status=skipped
if [ -n "${workout_id:-}" ]; then
  workout_delete_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X DELETE "$API/api/v1/scheduled-workouts/$workout_id" "${auth[@]}")
  workout_again_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X DELETE "$API/api/v1/scheduled-workouts/$workout_id" "${auth[@]}")
fi
if [ "$log_delete_status" = "204" ] && [ "$log_gone_status" = "404" ] && [ "$log_again_status" = "404" ] && \
  [ "$workout_delete_status" = "204" ] && [ "$workout_again_status" = "404" ]; then
  ok "past day log and finished scheduled workout deleted; repeats answer 404"
else
  bad "past workout deletion failed (log=$log_delete_status/$log_gone_status/$log_again_status workout=$workout_delete_status/$workout_again_status)" "$(cat $SMOKE_TMP/smoke.body | head -c 200)"
fi

# ---------- 13i. mobility sessions (contract 1.4.0) ----------
step "13i. Mobility: create 201 → replay 200 → conflict 409 → 422s → list/get → delete 204/404; stats and participation unchanged"
mo_rest=$(python3 -c "from datetime import date,timedelta; print((date.today()-timedelta(days=3)).isoformat())")
mo_stats_before=$(curl -s "$API/api/v1/stats" "${auth[@]}")
mo_part_before=$(curl -s "$API/api/v1/participation?from=$mo_rest&to=$session_date" "${auth[@]}")
mo_payload="{\"date\":\"$mo_rest\",\"routine_id\":\"hips-and-hamstrings\",\"routine_name\":\" Hips and hamstrings \",\"context\":\"rest_day\",\"duration_seconds\":540,\"moves_completed\":7,\"moves_total\":8,\"content_version\":\"1\",\"operation_key\":\"smoke-mobility-a\"}"
mo_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/mobility-sessions" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-mobility-a" -d "$mo_payload")
mo_body=$(cat $SMOKE_TMP/smoke.body)
mo_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$mo_body" 2>/dev/null || true)
mo_replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/mobility-sessions" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-mobility-a" -d "$mo_payload")
mo_replay_body=$(cat $SMOKE_TMP/smoke.body)
mo_conflict_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/mobility-sessions" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-mobility-a" -d "${mo_payload/\"moves_completed\":7/\"moves_completed\":6}")
mo_conflict_body=$(cat $SMOKE_TMP/smoke.body)
mo_header_status=$(curl -s -o /dev/null -w "%{http_code}" -X POST "$API/api/v1/mobility-sessions" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: other-key" -d "$mo_payload")
mo_moves_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/mobility-sessions" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-mobility-b" \
  -d "$(echo "${mo_payload//smoke-mobility-a/smoke-mobility-b}" | sed 's/"moves_completed":7/"moves_completed":9/')")
mo_moves_body=$(cat $SMOKE_TMP/smoke.body)
mo_second_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/mobility-sessions" \
  "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: smoke-mobility-c" \
  -d "{\"date\":\"$session_date\",\"routine_id\":\"desk-reset\",\"routine_name\":\"Desk reset\",\"context\":\"cooldown\",\"duration_seconds\":300,\"moves_completed\":5,\"moves_total\":5,\"content_version\":\"1\",\"operation_key\":\"smoke-mobility-c\"}")
mo_second_body=$(cat $SMOKE_TMP/smoke.body)
mo_list_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/mobility-sessions?from=$mo_rest&to=$session_date" "${auth[@]}")
mo_list_body=$(cat $SMOKE_TMP/smoke.body)
mo_get_status=$(curl -s -o /dev/null -w "%{http_code}" "$API/api/v1/mobility-sessions/$mo_id" "${auth[@]}")
mo_stats_after=$(curl -s "$API/api/v1/stats" "${auth[@]}")
mo_part_after=$(curl -s "$API/api/v1/participation?from=$mo_rest&to=$session_date" "${auth[@]}")
mo_delete_status=$(curl -s -o /dev/null -w "%{http_code}" -X DELETE "$API/api/v1/mobility-sessions/$mo_id" "${auth[@]}")
mo_delete_again_status=$(curl -s -o /dev/null -w "%{http_code}" -X DELETE "$API/api/v1/mobility-sessions/$mo_id" "${auth[@]}")
mo_gone_status=$(curl -s -o /dev/null -w "%{http_code}" "$API/api/v1/mobility-sessions/$mo_id" "${auth[@]}")
mo_empty_body=$(curl -s "$API/api/v1/mobility-sessions?from=$mo_rest&to=$mo_rest" "${auth[@]}")
mo_range_status=$(curl -s -o /dev/null -w "%{http_code}" "$API/api/v1/mobility-sessions?from=2024-01-01&to=2025-01-02" "${auth[@]}")
if [ "$mo_status" = "201" ] && [ "$mo_replay_status" = "200" ] && [ "$mo_conflict_status" = "409" ] && [ "$mo_header_status" = "422" ] && \
  [ "$mo_moves_status" = "422" ] && [ "$mo_second_status" = "201" ] && [ "$mo_list_status" = "200" ] && [ "$mo_get_status" = "200" ] && \
  [ "$mo_delete_status" = "204" ] && [ "$mo_delete_again_status" = "404" ] && [ "$mo_gone_status" = "404" ] && [ "$mo_range_status" = "422" ] && \
  [ "$mo_stats_before" = "$mo_stats_after" ] && [ "$mo_part_before" = "$mo_part_after" ] && \
  python3 -c "import json,sys; c,r,x,m,s,l,e=[json.loads(v) for v in sys.argv[1:]]; assert c['id']==r['id'] and c['created_at']==r['created_at'] and c['routine_name']=='Hips and hamstrings' and c['context']=='rest_day' and c['operation_key']=='smoke-mobility-a' and 'request_hash' not in c; assert x['code']=='IDEMPOTENCY_CONFLICT'; assert m['details']['field']=='moves_completed'; assert [i['id'] for i in l]==[s['id'], c['id']]; assert e==[]" \
    "$mo_body" "$mo_replay_body" "$mo_conflict_body" "$mo_moves_body" "$mo_second_body" "$mo_list_body" "$mo_empty_body" 2>/dev/null; then
  ok "mobility entries replay, conflict, list newest first, delete once, and leave stats and participation unchanged"
else
  bad "mobility acceptance failed (create=$mo_status replay=$mo_replay_status conflict=$mo_conflict_status header=$mo_header_status moves=$mo_moves_status second=$mo_second_status list=$mo_list_status get=$mo_get_status delete=$mo_delete_status again=$mo_delete_again_status gone=$mo_gone_status range=$mo_range_status stats_same=$([ "$mo_stats_before" = "$mo_stats_after" ] && echo y || echo n) part_same=$([ "$mo_part_before" = "$mo_part_after" ] && echo y || echo n))" "$(echo "$mo_body $mo_list_body" | head -c 400)"
fi

# ---------- 13j. knee kit days (contract 1.7.0) ----------
step "13j. Knee Kit: day 201 → replay 201 → conflicts 409 → replace 200 (empty day kept) → 422s → range oldest first → export; stats and participation unchanged"
kk_stats_before=$(curl -s "$API/api/v1/stats" "${auth[@]}")
kk_part_before=$(curl -s "$API/api/v1/participation?from=$nu_before&to=$nu_today" "${auth[@]}")
kk_payload='{"completed_items":["morning-check","isometric-hold"],"morning_pain":3,"activity_pain":null,"sharp_pain":false,"limping":false,"expected_revision":0,"operation_key":"smoke-kk-a"}'
kk_status=$(nu_put "/api/v1/knee-kit/days/$nu_yesterday" "smoke-kk-a" "$kk_payload")
kk_body=$(cat $SMOKE_TMP/smoke.body)
kk_replay_status=$(nu_put "/api/v1/knee-kit/days/$nu_yesterday" "smoke-kk-a" "$kk_payload")
kk_replay_body=$(cat $SMOKE_TMP/smoke.body)
kk_idem_status=$(nu_put "/api/v1/knee-kit/days/$nu_yesterday" "smoke-kk-a" "${kk_payload/\"morning_pain\":3/\"morning_pain\":4}")
kk_idem_body=$(cat $SMOKE_TMP/smoke.body)
kk_stale_status=$(nu_put "/api/v1/knee-kit/days/$nu_yesterday" "smoke-kk-stale" '{"completed_items":[],"expected_revision":0,"operation_key":"smoke-kk-stale"}')
kk_stale_body=$(cat $SMOKE_TMP/smoke.body)
kk_replace_status=$(nu_put "/api/v1/knee-kit/days/$nu_yesterday" "smoke-kk-b" '{"completed_items":[],"expected_revision":1,"operation_key":"smoke-kk-b"}')
kk_replace_body=$(cat $SMOKE_TMP/smoke.body)
kk_second_status=$(nu_put "/api/v1/knee-kit/days/$nu_before" "smoke-kk-c" '{"completed_items":["wall-sit"],"activity_pain":6,"sharp_pain":true,"limping":true,"expected_revision":0,"operation_key":"smoke-kk-c"}')
kk_header_status=$(nu_put "/api/v1/knee-kit/days/$nu_today" "other-key" '{"completed_items":[],"expected_revision":0,"operation_key":"smoke-kk-d"}')
kk_dup_status=$(nu_put "/api/v1/knee-kit/days/$nu_today" "smoke-kk-e" '{"completed_items":["wall-sit","wall-sit"],"expected_revision":0,"operation_key":"smoke-kk-e"}')
kk_dup_body=$(cat $SMOKE_TMP/smoke.body)
kk_slug_status=$(nu_put "/api/v1/knee-kit/days/$nu_today" "smoke-kk-f" '{"completed_items":["Wall_Sit"],"expected_revision":0,"operation_key":"smoke-kk-f"}')
kk_pain_status=$(nu_put "/api/v1/knee-kit/days/$nu_today" "smoke-kk-g" '{"completed_items":[],"morning_pain":11,"expected_revision":0,"operation_key":"smoke-kk-g"}')
kk_pain_body=$(cat $SMOKE_TMP/smoke.body)
kk_missing_status=$(nu_put "/api/v1/knee-kit/days/$nu_today" "smoke-kk-h" '{"expected_revision":0,"operation_key":"smoke-kk-h"}')
kk_future_status=$(nu_put "/api/v1/knee-kit/days/$nu_tomorrow" "smoke-kk-i" '{"completed_items":[],"expected_revision":0,"operation_key":"smoke-kk-i"}')
kk_future_body=$(cat $SMOKE_TMP/smoke.body)
kk_range_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/knee-kit/days?from=$nu_before&to=$nu_today" "${auth[@]}")
kk_range_body=$(cat $SMOKE_TMP/smoke.body)
kk_empty_body=$(curl -s "$API/api/v1/knee-kit/days?from=2020-01-01&to=2020-01-31" "${auth[@]}")
kk_long_status=$(curl -s -o /dev/null -w "%{http_code}" "$API/api/v1/knee-kit/days?from=2024-01-01&to=2025-01-02" "${auth[@]}")
kk_export_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/export" "${auth[@]}")
kk_export_body=$(cat $SMOKE_TMP/smoke.body)
kk_stats_after=$(curl -s "$API/api/v1/stats" "${auth[@]}")
kk_part_after=$(curl -s "$API/api/v1/participation?from=$nu_before&to=$nu_today" "${auth[@]}")
if [ "$kk_status" = "201" ] && [ "$kk_replay_status" = "201" ] && [ "$kk_idem_status" = "409" ] && [ "$kk_stale_status" = "409" ] && \
  [ "$kk_replace_status" = "200" ] && [ "$kk_second_status" = "201" ] && [ "$kk_header_status" = "422" ] && [ "$kk_dup_status" = "422" ] && \
  [ "$kk_slug_status" = "422" ] && [ "$kk_pain_status" = "422" ] && [ "$kk_missing_status" = "422" ] && [ "$kk_future_status" = "422" ] && \
  [ "$kk_range_status" = "200" ] && [ "$kk_long_status" = "422" ] && [ "$kk_export_status" = "200" ] && \
  [ "$kk_stats_before" = "$kk_stats_after" ] && [ "$kk_part_before" = "$kk_part_after" ] && \
  python3 -c "
import json,sys
c,r,i,s,p,d,n,f,g,e,x=[json.loads(v) for v in sys.argv[1:12]]
before,yesterday=sys.argv[12:14]
assert c==r and c['date']==yesterday and c['revision']==1, 'create/replay'
assert c['completed_items']==['isometric-hold','morning-check'] and c['morning_pain']==3 and c['activity_pain'] is None, 'stored values'
assert c['sharp_pain'] is False and c['limping'] is False and 'user_id' not in c, 'flags'
assert i['code']=='IDEMPOTENCY_CONFLICT', 'idempotency'
assert s['code']=='REVISION_CONFLICT' and s['details']['actual_revision']==1 and s['resource']['id']==c['id'], 'stale'
assert p['id']==c['id'] and p['revision']==2 and p['completed_items']==[] and p['morning_pain'] is None, 'replace'
assert d['details']['field']=='completed_items' and n['details']['field']=='morning_pain' and f['details']['field']=='date', '422 fields'
assert [day['date'] for day in g['days']]==[before,yesterday] and g['days'][0]['completed_items']==['wall-sit'] and g['days'][0]['limping'] is True and g['days'][1]['revision']==2, 'range'
assert e=={'days':[]}, 'empty range'
k=x['knee_kit_days']
assert x['schema_version']==1 and [day['date'] for day in k]==[before,yesterday] and k[0]['activity_pain']==6 and k[0]['sharp_pain'] is True and k[1]['completed_items']==[], 'export'
" "$kk_body" "$kk_replay_body" "$kk_idem_body" "$kk_stale_body" "$kk_replace_body" "$kk_dup_body" "$kk_pain_body" "$kk_future_body" "$kk_range_body" "$kk_empty_body" "$kk_export_body" "$nu_before" "$nu_yesterday" 2>$SMOKE_TMP/smoke.kk.err; then
  ok "knee kit day created, replayed, conflicted on a changed payload and a stale revision, fully replaced to an empty day, validated, listed oldest first, exported, and left stats and participation unchanged"
else
  bad "knee kit acceptance failed (create=$kk_status replay=$kk_replay_status idem=$kk_idem_status stale=$kk_stale_status replace=$kk_replace_status second=$kk_second_status header=$kk_header_status dup=$kk_dup_status slug=$kk_slug_status pain=$kk_pain_status missing=$kk_missing_status future=$kk_future_status range=$kk_range_status long=$kk_long_status export=$kk_export_status stats_same=$([ "$kk_stats_before" = "$kk_stats_after" ] && echo y || echo n) part_same=$([ "$kk_part_before" = "$kk_part_after" ] && echo y || echo n))" "$(tail -n 1 $SMOKE_TMP/smoke.kk.err 2>/dev/null | head -c 300) $(echo "$kk_range_body" | head -c 300)"
fi

# ---------- 14. account deletion (LAST: wipes the smoke user) ----------
step "13j. Import: GET week lists logs; preview a Hevy CSV → commit 201 → replay 200 → week shows import_id → re-import adds nothing → delete 204/404"
import_csv=$SMOKE_TMP/smoke-import.csv
printf '%s\n' '"title","start_time","end_time","description","exercise_title","superset_id","exercise_notes","set_index","set_type","weight_lbs","reps","distance_miles","duration_seconds","rpe"' \
  '"Smoke Push","3 Mar 2025, 18:00","3 Mar 2025, 18:45","","Bench Press (Barbell)",,"",0,"warmup",95,10,,,' \
  '"Smoke Push","3 Mar 2025, 18:00","3 Mar 2025, 18:45","","Bench Press (Barbell)",,"",1,"normal",135,5,,,' \
  '"Smoke Push","3 Mar 2025, 18:00","3 Mar 2025, 18:45","","Smoke Custom Raise",,"",0,"normal",20,12,,,' > "$import_csv"
preview_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/imports/preview" "${auth[@]}" -F "file=@$import_csv;type=text/csv")
preview_body=$(cat $SMOKE_TMP/smoke.body)
import_key="smoke-import-v1"
commit_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/imports" "${auth[@]}" -H "Idempotency-Key: $import_key" \
  -F "file=@$import_csv;type=text/csv" -F "unmatched=keep" -F "operation_key=$import_key")
commit_body=$(cat $SMOKE_TMP/smoke.body)
import_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$commit_body" 2>/dev/null || true)
replay_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/imports" "${auth[@]}" -H "Idempotency-Key: $import_key" \
  -F "file=@$import_csv;type=text/csv" -F "unmatched=keep" -F "operation_key=$import_key")
replay_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$(cat $SMOKE_TMP/smoke.body)" 2>/dev/null || true)
week_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/logs?week=2025-03-03" "${auth[@]}")
week_ok=false
if [ "$week_status" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert [(l['date'], l['import_id']) for l in d]==[('2025-03-03', sys.argv[2])]" "$(cat $SMOKE_TMP/smoke.body)" "$import_id" 2>/dev/null; then
  week_ok=true
fi
day_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/logs/2025-03-03" "${auth[@]}")
day_body=$(cat $SMOKE_TMP/smoke.body)
again_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/imports/preview" "${auth[@]}" -F "file=@$import_csv;type=text/csv")
again_body=$(cat $SMOKE_TMP/smoke.body)
bad_status=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X POST "$API/api/v1/imports/preview" "${auth[@]}" -F "file=@$import_csv;type=text/csv;filename=x.csv" -F "file=@$import_csv")
delete_status=$(curl -s -o /dev/null -w "%{http_code}" -X DELETE "$API/api/v1/imports/$import_id" "${auth[@]}")
redelete_status=$(curl -s -o /dev/null -w "%{http_code}" -X DELETE "$API/api/v1/imports/$import_id" "${auth[@]}")
gone_status=$(curl -s -o /dev/null -w "%{http_code}" "$API/api/v1/logs/2025-03-03" "${auth[@]}")
if [ "$week_ok" = true ] && [ "$preview_status" = "200" ] && [ "$commit_status" = "201" ] && [ "$replay_status" = "200" ] && [ "$replay_id" = "$import_id" ] \
  && [ "$day_status" = "200" ] && [ "$bad_status" = "400" ] && [ "$delete_status" = "204" ] && [ "$redelete_status" = "404" ] && [ "$gone_status" = "404" ] \
  && python3 -c "
import json,sys
p=json.loads(sys.argv[1]); d=json.loads(sys.argv[2]); a=json.loads(sys.argv[3]); i=sys.argv[4]
assert p['source']=='hevy' and p['source_weight_unit']=='lb' and p['warmup_sets_skipped']==1 and p['keep']['set_count']==2 and p['skip']['set_count']==1
assert p['unmatched_exercises']==[{'name':'Smoke Custom Raise','set_count':1}]
assert d['import_id']==i and d['type_id']=='other' and [s['exercise_name'] for s in d['set_logs']]==['Barbell Bench Press','Smoke Custom Raise']
assert a['days_already_present']==1 and a['keep']['day_count']==0
" "$preview_body" "$day_body" "$again_body" "$import_id" 2>/dev/null; then
  ok "week list 200; import previewed, committed once, replayed, deduped, and removed"
else
  bad "import acceptance failed (week=$week_status preview=$preview_status commit=$commit_status replay=$replay_status day=$day_status again=$again_status two-files=$bad_status delete=$delete_status/$redelete_status gone=$gone_status)" "$(echo "$day_body" | head -c 280)"
fi

# ---------- 13k. saved meals (contract 1.8.0) ----------
step "13k. Saved meals and day headings: own food → meal 201 → duplicate name 422 → list → log 201 (replay) → override log → bad item 422 → move entry → edit 200 → stale 409 → delete 204 → day keeps its entries"
sm_put() { curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X "$1" "$API$2" "${auth[@]}" -H "Content-Type: application/json" -H "Idempotency-Key: $3" -d "$4"; }
sm_get() { curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API$1" "${auth[@]}"; }
sm_del() { curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X DELETE "$API$1" "${auth[@]}" -H "Idempotency-Key: $2"; }
sm_today=$(python3 -c "from datetime import datetime,timezone; print(datetime.now(timezone.utc).date().isoformat())")
sm_food_status=$(sm_put POST "/api/v1/nutrition/foods" "smoke-sm-food" '{"name":"Smoke oats","serving":{"label":"1 cup","grams":80},"energy_kcal":300,"protein_g":10,"carbs_g":54,"fat_g":5,"operation_key":"smoke-sm-food"}')
sm_food_id=$(python3 -c "import json; print(json.load(open('$SMOKE_TMP/smoke.body'))['id'])" 2>/dev/null || echo none)
sm_item_cup="{\"food\":{\"id\":\"$sm_food_id\"},\"serving\":{\"label\":\"1 cup\",\"grams\":80},\"amount\":1}"
sm_item_100="{\"food\":{\"id\":\"$sm_food_id\"},\"serving\":{\"label\":\"100 g\",\"grams\":100},\"amount\":0.5}"
sm_create_body_in="{\"name\":\"Smoke breakfast\",\"section\":\"breakfast\",\"items\":[$sm_item_cup,$sm_item_100],\"operation_key\":\"smoke-sm-a\"}"
sm_create_status=$(sm_put POST "/api/v1/nutrition/meals" "smoke-sm-a" "$sm_create_body_in")
sm_create_body=$(cat $SMOKE_TMP/smoke.body)
sm_meal_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$sm_create_body" 2>/dev/null || echo none)
sm_create_replay_status=$(sm_put POST "/api/v1/nutrition/meals" "smoke-sm-a" "$sm_create_body_in")
sm_create_replay_body=$(cat $SMOKE_TMP/smoke.body)
sm_dup_status=$(sm_put POST "/api/v1/nutrition/meals" "smoke-sm-dup" "{\"name\":\"SMOKE BREAKFAST\",\"items\":[$sm_item_cup],\"operation_key\":\"smoke-sm-dup\"}")
sm_dup_body=$(cat $SMOKE_TMP/smoke.body)
sm_empty_status=$(sm_put POST "/api/v1/nutrition/meals" "smoke-sm-empty" '{"name":"Empty","items":[],"operation_key":"smoke-sm-empty"}')
sm_list_status=$(sm_get "/api/v1/nutrition/meals")
sm_list_body=$(cat $SMOKE_TMP/smoke.body)
sm_log_in="{\"meal\":{\"id\":\"$sm_meal_id\"},\"operation_key\":\"smoke-sm-log\"}"
sm_log_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/meal-logs" "smoke-sm-log" "$sm_log_in")
sm_log_body=$(cat $SMOKE_TMP/smoke.body)
sm_log_replay_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/meal-logs" "smoke-sm-log" "$sm_log_in")
sm_log_replay_body=$(cat $SMOKE_TMP/smoke.body)
sm_override_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/meal-logs" "smoke-sm-log2" "{\"meal\":{\"id\":\"$sm_meal_id\"},\"items\":[{\"food\":{\"id\":\"$sm_food_id\"},\"serving\":{\"label\":\"1 cup\",\"grams\":80},\"amount\":2}],\"section\":\"snacks\",\"operation_key\":\"smoke-sm-log2\"}")
sm_override_body=$(cat $SMOKE_TMP/smoke.body)
sm_bad_item_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/meal-logs" "smoke-sm-log3" "{\"meal\":{\"id\":\"$sm_meal_id\"},\"items\":[$sm_item_cup,{\"food\":{\"id\":\"00000000-0000-0000-0000-000000000000\"},\"serving\":{\"label\":\"1 cup\",\"grams\":80},\"amount\":1},{\"food\":{\"id\":\"11111111-1111-4111-8111-111111111111\"},\"serving\":{\"label\":\"1 cup\",\"grams\":80},\"amount\":1}],\"operation_key\":\"smoke-sm-log3\"}")
sm_bad_item_body=$(cat $SMOKE_TMP/smoke.body)
sm_unknown_item_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/meal-logs" "smoke-sm-log4" "{\"meal\":{\"id\":\"$sm_meal_id\"},\"items\":[$sm_item_cup,{\"food\":{\"id\":\"11111111-1111-4111-8111-111111111111\"},\"serving\":{\"label\":\"1 cup\",\"grams\":80},\"amount\":1}],\"operation_key\":\"smoke-sm-log4\"}")
sm_unknown_item_body=$(cat $SMOKE_TMP/smoke.body)
sm_future_status=$(sm_put POST "/api/v1/nutrition/days/2999-01-01/meal-logs" "smoke-sm-log5" "{\"meal\":{\"id\":\"$sm_meal_id\"},\"operation_key\":\"smoke-sm-log5\"}")
sm_day_status=$(sm_get "/api/v1/nutrition/days/$sm_today/entries")
sm_day_body=$(cat $SMOKE_TMP/smoke.body)
sm_move_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['entries'][0]['id'])" "$sm_log_body" 2>/dev/null || echo none)
sm_move_status=$(sm_put PUT "/api/v1/nutrition/entries/$sm_move_id/section" "smoke-sm-mv" '{"section":"lunch","expected_revision":1,"operation_key":"smoke-sm-mv"}')
sm_move_body=$(cat $SMOKE_TMP/smoke.body)
sm_move_stale_status=$(sm_put PUT "/api/v1/nutrition/entries/$sm_move_id/section" "smoke-sm-mv2" '{"section":"dinner","expected_revision":1,"operation_key":"smoke-sm-mv2"}')
sm_move_bad_status=$(sm_put PUT "/api/v1/nutrition/entries/$sm_move_id/section" "smoke-sm-mv3" '{"section":"brunch","expected_revision":2,"operation_key":"smoke-sm-mv3"}')
sm_move_bad_body=$(cat $SMOKE_TMP/smoke.body)
sm_clear_status=$(sm_put PUT "/api/v1/nutrition/entries/$sm_move_id/section" "smoke-sm-mv4" '{"section":null,"expected_revision":2,"operation_key":"smoke-sm-mv4"}')
sm_clear_body=$(cat $SMOKE_TMP/smoke.body)
sm_entry_section_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/entries" "smoke-sm-e" '{"quick_add":{"protein_g":5},"section":"dinner","operation_key":"smoke-sm-e"}')
sm_entry_section_body=$(cat $SMOKE_TMP/smoke.body)
sm_entry_section_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['entry']['id'])" "$sm_entry_section_body" 2>/dev/null || echo none)
sm_entry_bad_section_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/entries" "smoke-sm-e2" '{"quick_add":{"protein_g":5},"section":"Dinner","operation_key":"smoke-sm-e2"}')
sm_entry_section_del_status=$(sm_del "/api/v1/nutrition/entries/$sm_entry_section_id?expected_revision=1" "smoke-sm-ed")
sm_update_status=$(sm_put PUT "/api/v1/nutrition/meals/$sm_meal_id" "smoke-sm-u" "{\"name\":\"Smoke brunch\",\"items\":[$sm_item_100],\"expected_revision\":1,\"operation_key\":\"smoke-sm-u\"}")
sm_update_body=$(cat $SMOKE_TMP/smoke.body)
sm_stale_status=$(sm_put PUT "/api/v1/nutrition/meals/$sm_meal_id" "smoke-sm-s" "{\"name\":\"Smoke stale\",\"items\":[$sm_item_100],\"expected_revision\":1,\"operation_key\":\"smoke-sm-s\"}")
sm_stale_body=$(cat $SMOKE_TMP/smoke.body)
sm_delete_status=$(sm_del "/api/v1/nutrition/meals/$sm_meal_id?expected_revision=2" "smoke-sm-d")
sm_gone_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/meal-logs" "smoke-sm-log6" "{\"meal\":{\"id\":\"$sm_meal_id\"},\"operation_key\":\"smoke-sm-log6\"}")
sm_after_status=$(sm_get "/api/v1/nutrition/days/$sm_today/entries")
sm_after_body=$(cat $SMOKE_TMP/smoke.body)
sm_after_list_status=$(sm_get "/api/v1/nutrition/meals")
sm_after_list_body=$(cat $SMOKE_TMP/smoke.body)
sm_export_status=$(sm_get "/api/v1/export")
sm_export_body=$(cat $SMOKE_TMP/smoke.body)
if [ "$sm_food_status" = "201" ] && [ "$sm_create_status" = "201" ] && [ "$sm_create_replay_status" = "201" ] && [ "$sm_dup_status" = "422" ] && [ "$sm_empty_status" = "422" ] && \
   [ "$sm_list_status" = "200" ] && [ "$sm_log_status" = "201" ] && [ "$sm_log_replay_status" = "201" ] && [ "$sm_override_status" = "201" ] && \
   [ "$sm_bad_item_status" = "422" ] && [ "$sm_unknown_item_status" = "422" ] && [ "$sm_future_status" = "422" ] && [ "$sm_day_status" = "200" ] && \
   [ "$sm_update_status" = "200" ] && [ "$sm_stale_status" = "409" ] && [ "$sm_delete_status" = "204" ] && [ "$sm_gone_status" = "404" ] && \
   [ "$sm_move_status" = "200" ] && [ "$sm_move_stale_status" = "409" ] && [ "$sm_move_bad_status" = "422" ] && [ "$sm_clear_status" = "200" ] && \
   [ "$sm_entry_section_status" = "201" ] && [ "$sm_entry_bad_section_status" = "422" ] && [ "$sm_entry_section_del_status" = "200" ] && \
   [ "$sm_after_status" = "200" ] && [ "$sm_after_list_status" = "200" ] && [ "$sm_export_status" = "200" ] && \
   python3 -c "
import json,sys
cr,crr,dup,ls,lg,lgr,ov,bi,ui,day,up,st,af,al,ex,mv,mvb,cl,es=[json.loads(x) for x in sys.argv[1:]]
assert cr['section']=='breakfast', 'a saved meal remembers its heading'
assert all(e['section']=='breakfast' for e in lg['entries']), 'a meal logs under its own heading'
assert ov['entries'][0]['section']=='snacks', 'a log may name another heading'
assert mv['entry']['section']=='lunch' and mv['entry']['revision']==2
assert all(mv['entry'][k]==lg['entries'][0][k] for k in ('energy_kcal','protein_g','carbs_g','fat_g','amount','serving','logged_at')), 'a move changes nothing but the heading'
assert mv['day']['revision']==day['day']['revision'] and mv['day']['energy_kcal']==day['day']['energy_kcal'], 'a move leaves the day alone'
assert mvb['code']=='VALIDATION_ERROR' and mvb['details']=={'field':'section'}
assert cl['entry']['section'] is None and cl['entry']['revision']==3
assert es['entry']['kind']=='quick_add' and es['entry']['section']=='dinner'
assert up['section'] is None, 'a replace without a heading clears it'
assert cr['name']=='Smoke breakfast' and cr['revision']==1 and cr['last_logged_at'] is None and len(cr['items'])==2
assert [i['serving']['grams'] for i in cr['items']]==[80,100] and all(i['available'] for i in cr['items'])
assert cr['items'][0]['energy_kcal']==300 and cr['items'][0]['protein_g']==10 and cr['items'][1]['energy_kcal']==188 and cr['items'][1]['protein_g']==6.3
assert cr['totals']=={'energy_kcal':488,'protein_g':16.3,'carbs_g':87.8,'fat_g':8.2}, cr['totals']
assert cr['items'][0]['food']['source']=='own' and 'per_100g' in cr['items'][0]['food']
assert crr['id']==cr['id'], 'verbatim create replay returns the same meal'
assert dup['code']=='VALIDATION_ERROR' and dup['details']=={'field':'name'}
assert [m['id'] for m in ls['meals']]==[cr['id']]
assert len(lg['entries'])==2 and lg['converted']==[] and [e['serving']['grams'] for e in lg['entries']]==[80,100]
assert all(e['kind']=='food' and e['revision']==1 and 'meal' not in e for e in lg['entries'])
assert lg['day']['source']=='foods' and lg['day']['energy_kcal']==488 and lg['day']['protein_g']==16.3
assert [e['id'] for e in lgr['entries']]==[e['id'] for e in lg['entries']] and lgr['day']['revision']==lg['day']['revision'], 'verbatim log replay'
assert len(ov['entries'])==1 and ov['entries'][0]['amount']==2 and ov['day']['energy_kcal']==1088
assert bi['code']=='VALIDATION_ERROR' and bi['details']=={'field':'items','index':1}, bi
assert ui['details']=={'field':'items','index':1}
assert len(day['entries'])==3 and day['day']['energy_kcal']==1088, 'failed logs added nothing'
assert up['name']=='Smoke brunch' and up['revision']==2 and len(up['items'])==1 and up['last_logged_at'] is not None
assert st['code']=='REVISION_CONFLICT' and st['details']=={'expected_revision':1,'actual_revision':2} and st['resource']['name']=='Smoke brunch'
assert len(af['entries'])==3 and af['day']['energy_kcal']==1088, 'deleting the meal leaves the logged day alone'
assert al['meals']==[]
assert ex['nutrition']['saved_meals']==[]
" "$sm_create_body" "$sm_create_replay_body" "$sm_dup_body" "$sm_list_body" "$sm_log_body" "$sm_log_replay_body" "$sm_override_body" "$sm_bad_item_body" "$sm_unknown_item_body" "$sm_day_body" "$sm_update_body" "$sm_stale_body" "$sm_after_body" "$sm_after_list_body" "$sm_export_body" "$sm_move_body" "$sm_move_bad_body" "$sm_clear_body" "$sm_entry_section_body"; then
  ok "saved meals: meal saved with values computed from its foods and replayed; duplicate name and empty items rejected; listed; logged as ordinary entries with the day as their sum and replayed without logging twice; override list logged without changing the meal; a bad item named its index and logged nothing; future date rejected; edit advanced the revision; stale revision conflicted with the meal; delete left the logged day alone; a deleted meal is the shared 404; headings: the meal logged under its own heading and under one named by the log, an entry moved and cleared with nothing else changed, an unknown heading rejected"
else
  bad "saved meals acceptance failed (food=$sm_food_status create=$sm_create_status replay=$sm_create_replay_status dup=$sm_dup_status empty=$sm_empty_status list=$sm_list_status log=$sm_log_status log_replay=$sm_log_replay_status override=$sm_override_status bad_item=$sm_bad_item_status unknown_item=$sm_unknown_item_status future=$sm_future_status day=$sm_day_status update=$sm_update_status stale=$sm_stale_status delete=$sm_delete_status gone=$sm_gone_status after=$sm_after_status move=$sm_move_status move_stale=$sm_move_stale_status move_bad=$sm_move_bad_status clear=$sm_clear_status entry_section=$sm_entry_section_status entry_bad_section=$sm_entry_bad_section_status)" "$(echo "$sm_create_body $sm_log_body $sm_bad_item_body" | head -c 600)"
fi

# ---------- 13k2. meal prep (contract 1.31.0) ----------
step "13k2. Meal prep: meal → batch 201 (replay) → list with shopping → portions 200 → cook 200 → stale 409 → log a portion 201 (replay) → last portion finishes → one more stays at zero → back to cook → remove 204 → day keeps its entries"
mp_meal_status=$(sm_put POST "/api/v1/nutrition/meals" "smoke-mp-meal" "{\"name\":\"Smoke prep\",\"section\":\"lunch\",\"items\":[$sm_item_cup,$sm_item_100],\"operation_key\":\"smoke-mp-meal\"}")
mp_meal_id=$(python3 -c "import json; print(json.load(open('$SMOKE_TMP/smoke.body'))['id'])" 2>/dev/null || echo none)
mp_before_status=$(sm_get "/api/v1/nutrition/days/$sm_today/entries")
mp_before_body=$(cat $SMOKE_TMP/smoke.body)
mp_add_in="{\"meal\":{\"id\":\"$mp_meal_id\"},\"portions\":3,\"note\":\"  Freeze one  \",\"operation_key\":\"smoke-mp-a\"}"
mp_add_status=$(sm_put POST "/api/v1/nutrition/prep/batches" "smoke-mp-a" "$mp_add_in")
mp_add_body=$(cat $SMOKE_TMP/smoke.body)
mp_batch_id=$(python3 -c "import json,sys; print(json.loads(sys.argv[1])['id'])" "$mp_add_body" 2>/dev/null || echo none)
mp_add_replay_status=$(sm_put POST "/api/v1/nutrition/prep/batches" "smoke-mp-a" "$mp_add_in")
mp_add_replay_body=$(cat $SMOKE_TMP/smoke.body)
mp_bad_portions_status=$(sm_put POST "/api/v1/nutrition/prep/batches" "smoke-mp-bad" "{\"meal\":{\"id\":\"$mp_meal_id\"},\"portions\":31,\"operation_key\":\"smoke-mp-bad\"}")
mp_bad_portions_body=$(cat $SMOKE_TMP/smoke.body)
mp_unknown_meal_status=$(sm_put POST "/api/v1/nutrition/prep/batches" "smoke-mp-unk" '{"meal":{"id":"11111111-1111-4111-8111-111111111111"},"portions":2,"operation_key":"smoke-mp-unk"}')
mp_list_status=$(curl -s -D $SMOKE_TMP/smoke.headers -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/nutrition/prep" "${auth[@]}")
mp_list_body=$(cat $SMOKE_TMP/smoke.body)
mp_contract=$(tr -d '\r' < $SMOKE_TMP/smoke.headers | awk 'tolower($1)=="x-gympulse-contract:" {print $2}')
mp_portions_status=$(sm_put PUT "/api/v1/nutrition/prep/batches/$mp_batch_id" "smoke-mp-p" '{"portions":2,"expected_revision":1,"operation_key":"smoke-mp-p"}')
mp_portions_body=$(cat $SMOKE_TMP/smoke.body)
mp_empty_change_status=$(sm_put PUT "/api/v1/nutrition/prep/batches/$mp_batch_id" "smoke-mp-e" '{"expected_revision":2,"operation_key":"smoke-mp-e"}')
mp_left_early_status=$(sm_put PUT "/api/v1/nutrition/prep/batches/$mp_batch_id" "smoke-mp-le" '{"portions_left":1,"expected_revision":2,"operation_key":"smoke-mp-le"}')
mp_left_early_body=$(cat $SMOKE_TMP/smoke.body)
mp_cook_status=$(sm_put PUT "/api/v1/nutrition/prep/batches/$mp_batch_id" "smoke-mp-c" '{"cooked":true,"expected_revision":2,"operation_key":"smoke-mp-c"}')
mp_cook_body=$(cat $SMOKE_TMP/smoke.body)
mp_stale_status=$(sm_put PUT "/api/v1/nutrition/prep/batches/$mp_batch_id" "smoke-mp-s" '{"note":null,"expected_revision":2,"operation_key":"smoke-mp-s"}')
mp_stale_body=$(cat $SMOKE_TMP/smoke.body)
mp_cooked_list_status=$(sm_get "/api/v1/nutrition/prep")
mp_cooked_list_body=$(cat $SMOKE_TMP/smoke.body)
mp_log_in="{\"batch\":{\"id\":\"$mp_batch_id\"},\"operation_key\":\"smoke-mp-log\"}"
mp_log_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/prep-logs" "smoke-mp-log" "$mp_log_in")
mp_log_body=$(cat $SMOKE_TMP/smoke.body)
mp_log_replay_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/prep-logs" "smoke-mp-log" "$mp_log_in")
mp_log_replay_body=$(cat $SMOKE_TMP/smoke.body)
mp_last_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/prep-logs" "smoke-mp-log2" "{\"batch\":{\"id\":\"$mp_batch_id\"},\"section\":\"dinner\",\"operation_key\":\"smoke-mp-log2\"}")
mp_last_body=$(cat $SMOKE_TMP/smoke.body)
mp_extra_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/prep-logs" "smoke-mp-log3" "{\"batch\":{\"id\":\"$mp_batch_id\"},\"operation_key\":\"smoke-mp-log3\"}")
mp_extra_body=$(cat $SMOKE_TMP/smoke.body)
mp_future_status=$(sm_put POST "/api/v1/nutrition/days/2999-01-01/prep-logs" "smoke-mp-log4" "{\"batch\":{\"id\":\"$mp_batch_id\"},\"operation_key\":\"smoke-mp-log4\"}")
mp_unknown_batch_status=$(sm_put POST "/api/v1/nutrition/days/$sm_today/prep-logs" "smoke-mp-log5" '{"batch":{"id":"11111111-1111-4111-8111-111111111111"},"operation_key":"smoke-mp-log5"}')
mp_finished_list_status=$(sm_get "/api/v1/nutrition/prep")
mp_finished_list_body=$(cat $SMOKE_TMP/smoke.body)
mp_meal_delete_status=$(sm_del "/api/v1/nutrition/meals/$mp_meal_id?expected_revision=1" "smoke-mp-md")
mp_back_status=$(sm_put PUT "/api/v1/nutrition/prep/batches/$mp_batch_id" "smoke-mp-b" '{"cooked":false,"note":null,"expected_revision":6,"operation_key":"smoke-mp-b"}')
mp_back_body=$(cat $SMOKE_TMP/smoke.body)
mp_export_status=$(sm_get "/api/v1/export")
mp_export_body=$(cat $SMOKE_TMP/smoke.body)
mp_remove_stale_status=$(sm_del "/api/v1/nutrition/prep/batches/$mp_batch_id?expected_revision=6" "smoke-mp-rs")
mp_remove_status=$(sm_del "/api/v1/nutrition/prep/batches/$mp_batch_id?expected_revision=7" "smoke-mp-r")
mp_remove_replay_status=$(sm_del "/api/v1/nutrition/prep/batches/$mp_batch_id?expected_revision=7" "smoke-mp-r")
mp_gone_status=$(sm_put PUT "/api/v1/nutrition/prep/batches/$mp_batch_id" "smoke-mp-g" '{"cooked":true,"expected_revision":7,"operation_key":"smoke-mp-g"}')
mp_after_status=$(sm_get "/api/v1/nutrition/days/$sm_today/entries")
mp_after_body=$(cat $SMOKE_TMP/smoke.body)
mp_after_list_status=$(sm_get "/api/v1/nutrition/prep")
mp_after_list_body=$(cat $SMOKE_TMP/smoke.body)
if [ "$mp_meal_status" = "201" ] && [ "$mp_before_status" = "200" ] && [ "$mp_add_status" = "201" ] && [ "$mp_add_replay_status" = "201" ] && \
   [ "$mp_bad_portions_status" = "422" ] && [ "$mp_unknown_meal_status" = "404" ] && [ "$mp_list_status" = "200" ] && [ "$mp_contract" = "1.32.0" ] && \
   [ "$mp_portions_status" = "200" ] && [ "$mp_empty_change_status" = "422" ] && [ "$mp_left_early_status" = "422" ] && [ "$mp_cook_status" = "200" ] && \
   [ "$mp_stale_status" = "409" ] && [ "$mp_cooked_list_status" = "200" ] && [ "$mp_log_status" = "201" ] && [ "$mp_log_replay_status" = "201" ] && \
   [ "$mp_last_status" = "201" ] && [ "$mp_extra_status" = "201" ] && [ "$mp_future_status" = "422" ] && [ "$mp_unknown_batch_status" = "404" ] && \
   [ "$mp_finished_list_status" = "200" ] && [ "$mp_meal_delete_status" = "204" ] && [ "$mp_back_status" = "200" ] && [ "$mp_export_status" = "200" ] && \
   [ "$mp_remove_stale_status" = "409" ] && [ "$mp_remove_status" = "204" ] && [ "$mp_remove_replay_status" = "204" ] && [ "$mp_gone_status" = "404" ] && \
   [ "$mp_after_status" = "200" ] && [ "$mp_after_list_status" = "200" ] && \
   python3 -c "
import json,sys
bf,ad,adr,bp,ls,po,le,ck,st,cl,lg,lgr,la,xt,fl,bk,ex,af,al=[json.loads(x) for x in sys.argv[1:]]
base=bf['day']['energy_kcal']
assert ad['state']=='to_cook' and ad['portions']==3 and ad['portions_left']==3 and ad['cooked_at'] is None and ad['finished_at'] is None and ad['revision']==1
assert ad['name']=='Smoke prep' and ad['section']=='lunch' and ad['note']=='Freeze one', 'a batch copies the meal and trims its note'
assert [i['serving']['grams'] for i in ad['items']]==[80,100] and [i['amount'] for i in ad['items']]==[1,0.5]
assert [i['batch_amount'] for i in ad['items']]==[3,1.5] and [i['batch_grams'] for i in ad['items']]==[240,150], 'whole-batch amounts'
assert ad['totals']=={'energy_kcal':488,'protein_g':16.3,'carbs_g':87.8,'fat_g':8.2}, 'totals are one portion'
assert adr['id']==ad['id'], 'verbatim add replay returns the same batch'
assert bp['code']=='VALIDATION_ERROR' and bp['details']=={'field':'portions'}
assert [b['id'] for b in ls['to_cook']]==[ad['id']] and ls['ready']==[] and ls['finished']==[]
assert len(ls['shopping'])==1 and ls['shopping'][0]['grams']==390 and 'serving' not in ls['shopping'][0], 'one line per food; two servings give grams alone'
assert ls['drafts']=={'enabled':True,'request':False,'limit':0,'remaining_today':0,'resets_at':None}, 'the engine writes drafts when no provider is configured'
assert po['portions']==2 and po['portions_left']==2 and po['revision']==2
assert le['details']=={'field':'portions_left'}, 'portions_left needs a cooked batch'
assert ck['state']=='ready' and ck['cooked_at'] is not None and ck['portions_left']==2 and ck['revision']==3
assert st['code']=='REVISION_CONFLICT' and st['details']=={'expected_revision':2,'actual_revision':3} and st['resource']['id']==ad['id']
assert cl['to_cook']==[] and [b['id'] for b in cl['ready']]==[ad['id']] and cl['shopping']==[], 'a cooked batch needs nothing bought'
assert len(lg['entries'])==2 and lg['converted']==[] and all(e['kind']=='food' and e['section']=='lunch' and 'batch' not in e for e in lg['entries'])
assert lg['day']['energy_kcal']==base+488 and lg['batch']['portions_left']==1 and lg['batch']['state']=='ready' and lg['batch']['revision']==4
assert [e['id'] for e in lgr['entries']]==[e['id'] for e in lg['entries']] and lgr['batch']['portions_left']==1, 'a replayed log moves nothing'
assert la['batch']['state']=='finished' and la['batch']['portions_left']==0 and la['batch']['finished_at'] is not None and la['entries'][0]['section']=='dinner'
assert xt['batch']['portions_left']==0 and xt['batch']['state']=='finished' and len(xt['entries'])==2 and xt['day']['energy_kcal']==base+3*488, 'a log at zero lands and the count stays at zero'
assert fl['to_cook']==[] and fl['ready']==[] and [b['id'] for b in fl['finished']]==[ad['id']]
assert bk['state']=='to_cook' and bk['portions_left']==2 and bk['cooked_at'] is None and bk['finished_at'] is None and bk['note'] is None and bk['source_meal_id'] is None and len(bk['items'])==2, 'a batch outlives its meal'
pb=ex['nutrition']['prep_batches']
assert len(pb)==1 and pb[0]['name']=='Smoke prep' and pb[0]['state']=='to_cook' and pb[0]['portions']==2 and len(pb[0]['items'])==2 and 'energy_kcal' not in pb[0]['items'][0]
assert len(af['entries'])==len(bf['entries'])+6 and af['day']['energy_kcal']==base+3*488, 'removing the batch leaves the logged day alone'
assert al['to_cook']==[] and al['ready']==[] and al['finished']==[] and al['shopping']==[]
" "$mp_before_body" "$mp_add_body" "$mp_add_replay_body" "$mp_bad_portions_body" "$mp_list_body" "$mp_portions_body" "$mp_left_early_body" "$mp_cook_body" "$mp_stale_body" "$mp_cooked_list_body" "$mp_log_body" "$mp_log_replay_body" "$mp_last_body" "$mp_extra_body" "$mp_finished_list_body" "$mp_back_body" "$mp_export_body" "$mp_after_body" "$mp_after_list_body"; then
  ok "meal prep: batch added as a copy of the meal with one-portion totals and whole-batch amounts, replayed; 31 portions and an unknown meal rejected; listed with what to buy; portions changed while to cook; cooked; stale revision conflicted with the batch; a portion logged as ordinary entries with the day as their sum and replayed without counting twice; the last portion finished it; one more logged and the count stayed at zero; future date and unknown batch rejected; put back to cook after its meal was deleted; exported; removed and replayed; the logged day unchanged"
else
  bad "meal prep acceptance failed (meal=$mp_meal_status add=$mp_add_status replay=$mp_add_replay_status bad_portions=$mp_bad_portions_status unknown_meal=$mp_unknown_meal_status list=$mp_list_status contract=$mp_contract portions=$mp_portions_status empty=$mp_empty_change_status left_early=$mp_left_early_status cook=$mp_cook_status stale=$mp_stale_status log=$mp_log_status log_replay=$mp_log_replay_status last=$mp_last_status extra=$mp_extra_status future=$mp_future_status unknown_batch=$mp_unknown_batch_status meal_delete=$mp_meal_delete_status back=$mp_back_status export=$mp_export_status remove_stale=$mp_remove_stale_status remove=$mp_remove_status remove_replay=$mp_remove_replay_status gone=$mp_gone_status after=$mp_after_status)" "$(echo "$mp_add_body $mp_log_body $mp_back_body" | head -c 600)"
fi

# ---------- 13k3. prep drafts (contract 1.32.0) ----------
step "13k3. Prep drafts: draft 200 from the engine, sized to the target → refusals 422 → accept 201 (replay) → a taken name is numbered → a bad item saves nothing → batches listed"
pd_out=$(API="$API" TOKEN="$TOKEN" python3 - <<'PY' 2>&1
import json, os, urllib.request, urllib.error

API, TOKEN = os.environ["API"], os.environ["TOKEN"]

def call(method, path, body=None, key=None):
    headers = {"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json"}
    if key:
        headers["Idempotency-Key"] = key
    data = json.dumps(body).encode() if body is not None else None
    request = urllib.request.Request(API + path, data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(request) as response:
            raw = response.read()
            return response.status, (json.loads(raw) if raw else None)
    except urllib.error.HTTPError as error:
        raw = error.read()
        return error.code, (json.loads(raw) if raw else None)

status, target = call("GET", "/api/v1/nutrition/target")
assert status == 200 and target["energy_kcal"] and target["protein_g"], f"the smoke target carries calories and protein: {status} {target}"

status, draft = call("POST", "/api/v1/nutrition/prep/drafts", {"days": 4, "sections": ["dinner", "lunch"], "exclusions": ["dairy"], "request": "nothing spicy"})
assert status == 200, f"draft: {status} {draft}"
assert draft["written_by"] == "engine" and draft["fallback_reason"] == "not_configured" and draft["request_used"] is False and draft["reason"] is None
assert draft["days"] == 4 and draft["unfilled"] == [] and [m["section"] for m in draft["meals"]] == ["lunch", "dinner"]
sized = draft["sized_to"]
assert sized["energy_kcal"] > 0 and sized["protein_g"] == round(target["protein_g"]), f"sized to the target: {sized}"
assert abs(sized["energy_kcal"] - target["energy_kcal"]) <= 10 and sorted(sized["derived"]) == ["carbs_g", "fat_g"], f"a target without carbohydrate and fat names what was filled in: {sized}"
day_energy = 0
for meal in draft["meals"]:
    assert meal["portions"] == 4 and meal["note"] is None and 1 <= len(meal["name"]) <= 60 and meal["items"]
    assert sum(i["energy_kcal"] for i in meal["items"]) == meal["totals"]["energy_kcal"], "a meal is the sum of its items"
    assert abs(meal["totals"]["energy_kcal"] - meal["share"]["energy_kcal"]) <= 0.1 * meal["share"]["energy_kcal"], f"calories within a tenth of the share: {meal['totals']} {meal['share']}"
    assert abs(meal["totals"]["protein_g"] - meal["share"]["protein_g"]) <= 0.1 * meal["share"]["protein_g"], f"protein within a tenth of the share: {meal['totals']} {meal['share']}"
    assert all(i["available"] and i["food"]["source"] == "usda" for i in meal["items"])
    day_energy += meal["totals"]["energy_kcal"]
assert draft["day"]["energy_kcal"] == day_energy
assert draft["shopping"] and all(line["grams"] > 0 for line in draft["shopping"])
assert draft["drafts"] == {"enabled": True, "request": False, "limit": 0, "remaining_today": 0, "resets_at": None}

status, other = call("POST", "/api/v1/nutrition/prep/drafts", {"days": 4, "sections": ["lunch"], "variant": 1})
assert status == 200 and [i["food"]["id"] for i in other["meals"][0]["items"]] != [i["food"]["id"] for i in draft["meals"][0]["items"]], "another variant is another meal"

for body, field in [({"days": 8, "sections": ["lunch"]}, "days"), ({"days": 3, "sections": []}, "sections"), ({"days": 3, "sections": ["brunch"]}, "sections"),
                    ({"days": 3, "sections": ["lunch"], "exclusions": ["soy"]}, "exclusions"), ({"days": 3, "sections": ["lunch"], "preferred_proteins": ["white_rice"]}, "preferred_proteins"),
                    ({"days": 3, "sections": ["lunch"], "request": "x" * 201}, "request"), ({"days": 3, "sections": ["lunch"], "variant": 100}, "variant")]:
    status, refused = call("POST", "/api/v1/nutrition/prep/drafts", body)
    assert status == 422 and refused["code"] == "VALIDATION_ERROR" and refused["details"] == {"field": field}, f"{field}: {status} {refused}"

def kept(meal, name=None):
    return {"name": name or meal["name"], "section": meal["section"], "portions": meal["portions"],
            "items": [{"food": {"id": i["food"]["id"]}, "serving": i["serving"], "amount": i["amount"]} for i in meal["items"]]}

accept = {"meals": [kept(m) for m in draft["meals"]], "operation_key": "smoke-pd-a"}
status, accepted = call("POST", "/api/v1/nutrition/prep/drafts/accept", accept, "smoke-pd-a")
assert status == 201, f"accept: {status} {accepted}"
assert len(accepted["meals"]) == 2 and len(accepted["batches"]) == 2
for meal, batch, drafted in zip(accepted["meals"], accepted["batches"], draft["meals"]):
    assert batch["source_meal_id"] == meal["id"] and batch["name"] == meal["name"] == drafted["name"]
    assert batch["state"] == "to_cook" and batch["portions"] == 4 and batch["portions_left"] == 4
    assert batch["totals"] == drafted["totals"] == meal["totals"], "what was drafted is what was saved"
status, replay = call("POST", "/api/v1/nutrition/prep/drafts/accept", accept, "smoke-pd-a")
assert status == 201 and [b["id"] for b in replay["batches"]] == [b["id"] for b in accepted["batches"]], "a replay saves nothing new"
status, conflict = call("POST", "/api/v1/nutrition/prep/drafts/accept", {"meals": accept["meals"][:1], "operation_key": "smoke-pd-a"}, "smoke-pd-a")
assert status == 409 and conflict["code"] == "IDEMPOTENCY_CONFLICT", f"{status} {conflict}"
status, mismatch = call("POST", "/api/v1/nutrition/prep/drafts/accept", accept, "another-key")
assert status == 422 and mismatch["details"] == {"field": "Idempotency-Key"}, f"{status} {mismatch}"

again = {"meals": [kept(draft["meals"][0])], "operation_key": "smoke-pd-b"}
status, numbered = call("POST", "/api/v1/nutrition/prep/drafts/accept", again, "smoke-pd-b")
assert status == 201 and numbered["meals"][0]["name"] == draft["meals"][0]["name"] + " 2", f"a taken name is numbered: {status} {numbered}"

bad = kept(draft["meals"][1], "Never saved")
bad["items"].append({"food": {"id": "11111111-1111-4111-8111-111111111111"}, "serving": {"label": "100 g", "grams": 100}, "amount": 1})
status, refused = call("POST", "/api/v1/nutrition/prep/drafts/accept", {"meals": [kept(draft["meals"][0], "Also never saved"), bad], "operation_key": "smoke-pd-c"}, "smoke-pd-c")
assert status == 422 and refused["details"] == {"field": "meals", "meal": 1, "index": len(bad["items"]) - 1}, f"{status} {refused}"
status, portions = call("POST", "/api/v1/nutrition/prep/drafts/accept", {"meals": [dict(kept(draft["meals"][0], "Too many"), portions=31)], "operation_key": "smoke-pd-d"}, "smoke-pd-d")
assert status == 422 and portions["details"] == {"field": "meals", "meal": 0}, f"{status} {portions}"

status, listed = call("GET", "/api/v1/nutrition/prep")
assert status == 200 and len(listed["to_cook"]) == 3 and len(listed["shopping"]) > 0, f"three batches to cook: {status}"
status, meals = call("GET", "/api/v1/nutrition/meals")
names = [m["name"] for m in meals["meals"]]
assert "Never saved" not in names and "Also never saved" not in names and "Too many" not in names, f"a refused draft saved nothing: {names}"

# Leave the account as the later steps expect it.
for batch in listed["to_cook"]:
    status, _ = call("DELETE", f"/api/v1/nutrition/prep/batches/{batch['id']}?expected_revision={batch['revision']}", None, "smoke-pd-rm-" + batch["id"])
    assert status == 204, f"remove batch: {status}"
for meal in accepted["meals"] + numbered["meals"]:
    status, _ = call("DELETE", f"/api/v1/nutrition/meals/{meal['id']}?expected_revision={meal['revision']}", None, "smoke-pd-rmm-" + meal["id"])
    assert status == 204, f"remove meal: {status}"
print("ok")
PY
)
if [ "$(printf '%s' "$pd_out" | tail -n 1)" = "ok" ]; then
  ok "prep drafts: the engine drafted lunch and dinner within a tenth of each share of the target and said what it filled in; another variant differed; seven bad requests refused by field; accept saved each meal with its batch and replayed; a reused key, a mismatched header, a taken name, a bad item, and 31 portions each answered as the contract says; a refused draft saved nothing"
else
  bad "prep drafts acceptance failed" "$(printf '%s' "$pd_out" | tail -n 3)"
fi

step "13l. One active program (contract 1.10.0): save without starting → preview → start → weekdays hold → move → edit a weekday → remove the old program"
# Runs last among the program steps because it changes which program is active.
oap_out=$(API="$API" TOKEN="$TOKEN" python3 - <<'PY' 2>&1
import json, os, sys, urllib.request, urllib.error, datetime, uuid

API, TOKEN = os.environ["API"], os.environ["TOKEN"]

def call(method, path, body=None, key=None):
    headers = {"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json"}
    if key:
        headers["Idempotency-Key"] = key
    data = json.dumps(body).encode() if body is not None else None
    request = urllib.request.Request(API + path, data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(request) as response:
            raw = response.read()
            return response.status, (json.loads(raw) if raw else None)
    except urllib.error.HTTPError as error:
        raw = error.read()
        return error.code, (json.loads(raw) if raw else None)

def check(condition, message, evidence=None):
    if not condition:
        print("FAIL: " + message + " :: " + json.dumps(evidence)[:400])
        sys.exit(1)

def weekday(date):
    return datetime.date.fromisoformat(date).isoweekday()

run = uuid.uuid4().hex[:8]
today = datetime.datetime.now(datetime.timezone.utc).date()
tomorrow = (today + datetime.timedelta(days=1)).isoformat()
exercise = {"name": "Squat", "category": "legs", "modality": "strength", "exercise_order": 1, "target_sets": 2, "target_reps": 5}
# The first Saturday the started program can reach, and that week's shorter target.
first_saturday = today + datetime.timedelta(days=1 + (6 - (today.isoweekday() % 7 + 1)) % 7)
short_week = {"week_start": (first_saturday - datetime.timedelta(days=5)).isoformat(), "target_duration_minutes": 45, "recovery": True}

status, programs = call("GET", "/api/v1/programs")
check(status == 200, "program list", programs)
previous = [p for p in programs["programs"] if p["active"]]
check(all(isinstance(u.get("weekdays"), list) for p in programs["programs"] for u in p["workouts"]), "every unit carries a weekdays array", programs)

# Save without starting.
key = "smoke-oap-save-" + run
status, saved = call("POST", "/api/v1/programs", {
    "name": "Smoke week " + run, "primary_goal": "strength", "active": False, "operation_key": key,
    "workouts": [
        {"name": "Push", "sequence_position": 1, "weekdays": [1], "exercises": [exercise]},
        {"name": "Pull", "sequence_position": 2, "weekdays": [3, 5], "exercises": [exercise]},
        {"kind": "sport", "name": "Volleyball", "sequence_position": 3, "weekdays": [6],
         "sport": {"sport_id": "volleyball", "sport_name": "Volleyball", "target_duration_minutes": 90, "intensity": "easy"},
         "week_targets": [short_week]},
    ]}, key)
check(status == 201 and saved["active"] is False, "save with active:false", saved)
check([u["weekdays"] for u in saved["workouts"]] == [[1], [3, 5], [6]], "weekdays stored", saved)
# Week-by-week sport targets (contract 1.24.0).
check([u.get("week_targets") for u in saved["workouts"]] == [[], [], [short_week]], "week_targets stored on the sport unit only", saved)
check(saved["workouts"][2]["sport"].get("intensity") == "easy", "sport intensity stored", saved)
key = "smoke-oap-week-bad-" + run
status, bad = call("POST", "/api/v1/programs", {"name": "Bad week", "primary_goal": "strength", "active": False, "operation_key": key,
    "workouts": [{"kind": "sport", "name": "Ride", "sequence_position": 1, "weekdays": [6],
        "sport": {"sport_id": "cycling", "sport_name": "Cycling", "target_duration_minutes": 60},
        "week_targets": [dict(short_week, week_start=first_saturday.isoformat())]}]}, key)
check(status == 422 and bad["details"]["field"] == "workouts", "a week_start that is not a Monday must be 422 workouts", bad)
status, programs = call("GET", "/api/v1/programs")
check([p["id"] for p in programs["programs"] if p["active"]] == [p["id"] for p in previous], "saving changed the active program", programs)

status, bad = call("POST", "/api/v1/programs", {"name": "Bad", "primary_goal": "strength", "active": False, "operation_key": "smoke-oap-bad-" + run,
    "workouts": [{"name": "Push", "sequence_position": 1, "weekdays": [8], "exercises": [exercise]}]}, "smoke-oap-bad-" + run)
check(status == 422 and bad["details"]["field"] == "workouts", "weekday 8 must be 422 workouts", bad)

# Preview writes nothing; apply starts.
request = {"program_id": saved["id"], "from": tomorrow}
status, preview = call("POST", "/api/v1/plan-transitions/preview", request)
check(status == 200 and preview["start_date"] == tomorrow and preview["off_availability"] is not None, "preview", preview)
check(preview["proposed_profile"] is None, "preview without a proposed profile", preview)
check((preview["replaces_program"] or {}).get("id") == (previous[0]["id"] if previous else None), "replaces_program", preview)
check(all(weekday(w["date"]) in {"Push": [1], "Pull": [3, 5], "Volleyball": [6]}[w["name"]] for w in preview["scheduled_workouts"]), "preview weekdays", preview)
status, programs = call("GET", "/api/v1/programs")
check([p["id"] for p in programs["programs"] if p["active"]] == [p["id"] for p in previous], "preview changed the active program", programs)

key = "smoke-oap-start-" + run
apply_body = dict(request, preview_token=preview["preview_token"], operation_key=key)
status, applied = call("POST", "/api/v1/plan-transitions/apply", apply_body, key)
check(status == 200 and applied["target_program"]["id"] == saved["id"] and applied["target_program"]["active"], "apply", applied)
status, replay = call("POST", "/api/v1/plan-transitions/apply", apply_body, key)
check(status == 200 and replay["target_program"]["id"] == saved["id"], "apply replay", replay)

# Five weeks ahead, with no further request: every session on its weekdays.
end = (today + datetime.timedelta(days=35)).isoformat()
status, schedule = call("GET", "/api/v1/schedule?from=%s&to=%s" % (tomorrow, end))
check(status == 200, "schedule read", schedule)
mine = [w for w in schedule["scheduled_workouts"] if w.get("program_id") == saved["id"]]
others = [w for w in schedule["scheduled_workouts"] if w.get("program_id") != saved["id"] and w["status"] == "planned"]
check(len(mine) >= 19 and not others, "the started program owns the future", {"mine": len(mine), "others": others[:2]})
check(all(weekday(w["date"]) in {"Push": [1], "Pull": [3, 5], "Volleyball": [6]}[w["name"]] for w in mine), "sessions sit on their weekdays", mine[:5])
check(len({(w["program_workout_id"], w["date"]) for w in mine}) == len(mine), "no duplicate unit-day", mine[:5])
volleyball = [w for w in mine if w["name"] == "Volleyball"]
check(all(w["sport"]["target_duration_minutes"] == (45 if w["date"] == first_saturday.isoformat() else 90) for w in volleyball)
      and any(w["date"] == first_saturday.isoformat() for w in volleyball), "a sport session takes its week's target", volleyball[:3])
check(all(w["sport"].get("intensity") == "easy" for w in volleyball), "a sport session snapshots intensity", volleyball[:3])

# Move one session; only it changes.
session = next(w for w in mine if w["name"] == "Pull")
target = (datetime.date.fromisoformat(session["date"]) + datetime.timedelta(days=1)).isoformat()
key = "smoke-oap-move-" + run
move = {"date": target, "expected_revision": session["revision"], "operation_key": key}
status, moved = call("POST", "/api/v1/scheduled-workouts/%s/move" % session["id"], move, key)
check(status == 200 and moved["date"] == target and moved["revision"] == session["revision"] + 1, "move", moved)
status, again = call("POST", "/api/v1/scheduled-workouts/%s/move" % session["id"], move, key)
check(status == 200 and again == moved, "move replay", again)
key = "smoke-oap-move-stale-" + run
status, stale = call("POST", "/api/v1/scheduled-workouts/%s/move" % session["id"], {"date": target, "expected_revision": session["revision"], "operation_key": key}, key)
check(status == 409 and stale["code"] == "REVISION_CONFLICT" and stale["resource"]["id"] == session["id"], "stale move", stale)
key = "smoke-oap-move-past-" + run
status, past = call("POST", "/api/v1/scheduled-workouts/%s/move" % session["id"], {"date": "2020-01-01", "expected_revision": moved["revision"], "operation_key": key}, key)
check(status == 422 and past["details"]["field"] == "date", "move into the past", past)

# Edit one weekday; the moved session of another unit stays where it is.
status, current = call("GET", "/api/v1/programs/" + saved["id"])
units = current["workouts"]
next(u for u in units if u["name"] == "Push")["weekdays"] = [2]
key = "smoke-oap-edit-" + run
status, edited = call("PUT", "/api/v1/programs/" + saved["id"], {"name": current["name"], "primary_goal": current["primary_goal"], "roadmap": current["roadmap"],
    "active": True, "workouts": units, "expected_revision": current["revision"], "operation_key": key}, key)
check(status == 200 and [u["id"] for u in edited["workouts"]] == [u["id"] for u in units], "edit keeps unit ids", edited)
status, schedule = call("GET", "/api/v1/schedule?from=%s&to=%s" % (tomorrow, end))
after = [w for w in schedule["scheduled_workouts"] if w.get("program_id") == saved["id"]]
push_days = {weekday(w["date"]) for w in after if w["name"] == "Push" and w["date"] > tomorrow}
check(push_days == {2}, "Push moved to Tuesdays", sorted(push_days))
check(any(w["id"] == session["id"] and w["date"] == target for w in after), "the one-off move survived the edit", [w for w in after if w["id"] == session["id"]])

# Weekly changes (contract 1.28.0): next week's Push takes a weight the program
# does not name, replays, refuses a second answer, and is put back by an undo.
monday = today + datetime.timedelta(days=8 - today.isoweekday())
sunday = monday + datetime.timedelta(days=6)
push = next(u for u in edited["workouts"] if u["name"] == "Push")
lift = push["exercises"][0]

def push_weights():
    code, week = call("GET", "/api/v1/schedule?from=%s&to=%s" % (monday.isoformat(), sunday.isoformat()))
    check(code == 200, "schedule of the changed week", week)
    return {s.get("target_weight") for w in week["scheduled_workouts"] if w["program_workout_id"] == push["id"] for s in w["required_sets"]}

key = "smoke-weekly-" + run
answer = {"operation_key": key, "week_start": monday.isoformat(), "changes": [{"kind": "lift_target", "answer": "accepted",
    "program_exercise_id": lift["id"], "from": {"target_reps": 5, "target_weight": None}, "to": {"target_reps": 5, "target_weight": 60}}]}
status, answered = call("POST", "/api/v1/weekly-changes", answer, key)
check(status == 201 and [c["status"] for c in answered["weekly_changes"]] == ["accepted"], "accept a weekly change", answered)
check(push_weights() == {60}, "the week's sets carry the accepted weight", sorted(push_weights(), key=str))
status, replay = call("POST", "/api/v1/weekly-changes", answer, key)
check(status == 201 and replay == answered, "weekly change replay", replay)
key = "smoke-weekly-again-" + run
status, again = call("POST", "/api/v1/weekly-changes", dict(answer, operation_key=key), key)
check(status == 409 and again["code"] == "WEEKLY_CHANGE_CONFLICT" and again["details"]["reason"] == "already_answered", "a second answer", again)
key = "smoke-weekly-tuesday-" + run
status, bad = call("POST", "/api/v1/weekly-changes", dict(answer, operation_key=key, week_start=(monday + datetime.timedelta(days=1)).isoformat()), key)
check(status == 422 and bad["details"]["field"] == "week_start", "a week that starts on a Tuesday", bad)
change = answered["weekly_changes"][0]
key = "smoke-weekly-undo-" + run
status, undone = call("POST", "/api/v1/weekly-changes/%s/undo" % change["id"], {"operation_key": key, "expected_revision": change["revision"]}, key)
check(status == 200 and undone["status"] == "undone" and push_weights() == {None}, "undo a weekly change", undone)
status, listed = call("GET", "/api/v1/weekly-changes?from=%s&to=%s" % (monday.isoformat(), sunday.isoformat()))
check(status == 200 and listed["weekly_changes"] == [undone], "weekly change list", listed)
check(listed.get("kinds") == ["lift_target", "lighter_week"], "the kinds the server accepts", listed)

# A lighter week (contract 1.29.0): next week's Push keeps 1 of its 2 sets,
# refuses a stale revision first, and has both sets again after an undo.
def push_week():
    code, week = call("GET", "/api/v1/schedule?from=%s&to=%s" % (monday.isoformat(), sunday.isoformat()))
    check(code == 200, "schedule of the lighter week", week)
    return next(w for w in week["scheduled_workouts"] if w["program_workout_id"] == push["id"])

planned = push_week()
check(len(planned["required_sets"]) == 2, "Push holds two sets", planned)
def lighter(key, revision):
    return {"operation_key": key, "week_start": monday.isoformat(), "changes": [{"kind": "lighter_week", "answer": "accepted",
        "workouts": [{"scheduled_workout_id": planned["id"], "expected_revision": revision, "exercises": [{"exercise_order": 1, "sets": 2, "keep": 1}]}]}]}
key = "smoke-lighter-stale-" + run
status, stale = call("POST", "/api/v1/weekly-changes", lighter(key, planned["revision"] + 1), key)
check(status == 409 and stale["code"] == "WEEKLY_CHANGE_CONFLICT" and stale["details"]["reason"] == "target_changed"
      and stale["details"]["scheduled_workout_id"] == planned["id"], "a lighter week against a stale workout", stale)
key = "smoke-lighter-" + run
status, accepted = call("POST", "/api/v1/weekly-changes", lighter(key, planned["revision"]), key)
week_change = accepted["weekly_changes"][0] if status == 201 else {}
check(status == 201 and week_change["kind"] == "lighter_week" and week_change["status"] == "accepted"
      and week_change["workouts"][0]["exercises"] == [{"exercise_order": 1, "exercise_name": "Squat", "sets": 2, "keep": 1}], "accept a lighter week", accepted)
lighter_push = push_week()
check([s["set_index"] for s in lighter_push["required_sets"]] == [1] and lighter_push["revision"] == planned["revision"] + 1, "Push keeps its first set", lighter_push)
status, replay = call("POST", "/api/v1/weekly-changes", lighter(key, planned["revision"]), key)
check(status == 201 and replay == accepted and len(push_week()["required_sets"]) == 1, "lighter week replay", replay)
status, lifts_only = call("GET", "/api/v1/weekly-changes?from=%s&to=%s" % (monday.isoformat(), sunday.isoformat()))
check(status == 200 and lifts_only["weekly_changes"] == [undone], "an app that names no kinds reads lifts only", lifts_only)
status, both = call("GET", "/api/v1/weekly-changes?from=%s&to=%s&kinds=lift_target,lighter_week" % (monday.isoformat(), sunday.isoformat()))
check(status == 200 and week_change in both["weekly_changes"] and len(both["weekly_changes"]) == 2, "weekly change list with kinds", both)
key = "smoke-lighter-undo-" + run
status, restored = call("POST", "/api/v1/weekly-changes/%s/undo" % week_change["id"], {"operation_key": key, "expected_revision": week_change["revision"]}, key)
check(status == 200 and restored["status"] == "undone" and [s["set_index"] for s in push_week()["required_sets"]] == [1, 2], "undo a lighter week", restored)

# The active program cannot be removed; the replaced one can.
status, conflict = call("DELETE", "/api/v1/programs/" + saved["id"])
check(status == 409 and conflict["code"] == "CONFLICT" and conflict["resource"]["id"] == saved["id"], "remove active", conflict)
if previous:
    status, _ = call("DELETE", "/api/v1/programs/" + previous[0]["id"])
    check(status == 204, "remove the replaced program", status)
    status, gone = call("DELETE", "/api/v1/programs/" + previous[0]["id"])
    check(status == 404, "remove again", gone)
print("OK")
PY
)
if [ "$(echo "$oap_out" | tail -1)" = "OK" ]; then
  ok "one active program: saved without starting; preview wrote nothing; start replayed; five weeks sat on their weekdays with no duplicates; a move changed one session, replayed, and refused a stale revision and a past date; a weekday edit kept unit ids and the moved session; a weekly change was accepted, replayed, refused twice, and undone (contract 1.28.0); a lighter week refused a stale workout, removed one set, replayed, and put it back (contract 1.29.0); the active program could not be removed and the replaced one could"
else
  bad "one active program acceptance failed" "$(echo "$oap_out" | tail -3 | head -c 600)"
fi

# ---------- 13m. macro calculator (contract 1.11.0) ----------
step "13m. Macro calculator (contract 1.11.0): options → calculate (stores nothing) → cycling keeps the week → exclusions and a swap → save 201 → replay → stale 409 → read → export → log an item and save a meal (1.12.0)"
mc_out=$(API="$API" TOKEN="$TOKEN" python3 - <<'PY' 2>&1
import json, os, sys, urllib.request, urllib.error, uuid

API, TOKEN = os.environ["API"], os.environ["TOKEN"]

def call(method, path, body=None, key=None):
    headers = {"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json"}
    if key:
        headers["Idempotency-Key"] = key
    data = json.dumps(body).encode() if body is not None else None
    request = urllib.request.Request(API + path, data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(request) as response:
            raw = response.read()
            return response.status, (json.loads(raw) if raw else None)
    except urllib.error.HTTPError as error:
        raw = error.read()
        return error.code, (json.loads(raw) if raw else None)

def check(condition, message, evidence=None):
    if not condition:
        print("FAIL: " + message + " :: " + json.dumps(evidence)[:400])
        sys.exit(1)

run = uuid.uuid4().hex[:8]
base = {"unit_system": "imperial", "weight": 180, "height": 70, "age_years": 30, "sex": "male",
        "strength_days": 4, "cardio_days": 1, "goal": "maintenance"}

status, options = call("GET", "/api/v1/nutrition/calculator/options")
check(status == 200 and len(options["goals"]) == 4 and len(options["activity_levels"]) == 3 and len(options["meals"]) == 4, "options", options)
check(all(f["source"] == "usda" and f["fdc_id"] > 0 for f in options["foods"]) and options["activity_levels"][-1]["max_sessions"] is None, "options foods", options["foods"][:2])
check(options["limits"]["imperial"]["weight"] == {"min": 66, "max": 660} and options["limits"]["age_years"] == {"min": 18, "max": 100}, "options limits", options["limits"])

status, missing = call("GET", "/api/v1/nutrition/plan")
check(status == 404 and missing["code"] == "NOT_FOUND", "no plan yet", missing)

status, plan = call("POST", "/api/v1/nutrition/calculate", base)
check(status == 200 and plan["bmr_kcal"] == 1783 and plan["tdee_kcal"] == 2763 and plan["target_kcal"] == 2763, "worked example energy", plan)
macros = plan["macros"]
check((macros["protein"]["g"], macros["carbs"]["g"], macros["fat"]["g"]) == (153, 405, 59) and sum(m["pct"] for m in macros.values()) == 100, "worked example macros", macros)
check(plan["activity"] == {"suggested_level": "moderate", "level": "moderate", "multiplier": 1.55} and plan["notices"] == [] and plan["carb_cycling"] is None, "activity and notices", plan["activity"])
meals = plan["meal_templates"][0]["meals"]
check(len(plan["meal_templates"]) == 1 and [m["name"] for m in meals] == ["Breakfast", "Lunch", "Pre/Post-Workout Fuel", "Dinner"], "four meals", [m["name"] for m in meals])
check(sum(m["target"]["protein_g"] for m in meals) == 153 and sum(m["target"]["carbs_g"] for m in meals) == 405 and sum(m["target"]["fat_g"] for m in meals) == 59, "meal targets sum to the day", [m["target"] for m in meals])
check(meals[2]["target"]["carbs_g"] == max(m["target"]["carbs_g"] for m in meals), "meal 3 carries the most carbohydrate", [m["target"] for m in meals])
status, still_missing = call("GET", "/api/v1/nutrition/plan")
check(status == 404, "calculate stores nothing", still_missing)

status, cycled = call("POST", "/api/v1/nutrition/calculate", dict(base, carb_cycling=True, goal="fat_loss"))
cyc = cycled["carb_cycling"]
check(status == 200 and cyc["training_days"] == 5 and cyc["rest_days"] == 2, "cycling days", cyc)
check(5 * cyc["training"]["carbs_g"] + 2 * cyc["rest"]["carbs_g"] == 7 * cycled["macros"]["carbs"]["g"], "cycled week keeps the carbohydrate total", cyc)
check(cyc["training"]["protein_g"] == cyc["rest"]["protein_g"] == cycled["macros"]["protein"]["g"] and cyc["training"]["fat_g"] == cyc["rest"]["fat_g"], "cycling leaves protein and fat alone", cyc)
check([t["day_type"] for t in cycled["meal_templates"]] == ["training", "rest"] and cycled["calorie_adjustment_kcal"] == -400, "training and rest templates", cycled["calorie_adjustment_kcal"])

tags = {f["id"]: f["tags"] for f in options["foods"]}
status, filtered = call("POST", "/api/v1/nutrition/calculate", dict(base, exclusions=["dairy", "nuts", "rice"], preferred_carbs=["potatoes", "oats", "banana"], meal_choices=[{"slot": 2, "carb": "flour_tortillas"}]))
served = [i["food"] for t in filtered["meal_templates"] for m in t["meals"] for i in m["items"]]
check(status == 200 and not any(set(tags[f]) & {"dairy", "nuts", "rice"} for f in served), "exclusions never served", served)
lunch = filtered["meal_templates"][0]["meals"][1]
check("flour_tortillas" in [i["food"] for i in lunch["items"]] and "potatoes" not in [i["food"] for i in lunch["items"]], "swap applied to lunch only", lunch["items"])

for field, bad in [("age_years", dict(base, age_years=17)), ("calorie_adjustment_kcal", dict(base, calorie_adjustment_kcal=-100)),
                   ("meal_choices", dict(base, exclusions=["rice"], meal_choices=[{"slot": 2, "carb": "white_rice"}])), ("unit_system", dict(base, unit_system="stone"))]:
    status, error = call("POST", "/api/v1/nutrition/calculate", bad)
    check(status == 422 and error["code"] == "VALIDATION_ERROR" and error["details"]["field"] == field, "422 on " + field, error)

key = "smoke-mc-" + run
save = dict(base, carb_cycling=True, exclusions=["dairy"], expected_revision=0, operation_key=key)
status, saved = call("PUT", "/api/v1/nutrition/profile", save, key)
check(status == 201 and saved["revision"] == 1 and saved["target_kcal"] == 2763 and saved["input"]["exclusions"] == ["dairy"], "save 201", saved)
status, replay = call("PUT", "/api/v1/nutrition/profile", save, key)
check(status == 201 and replay == saved, "verbatim retry replays", replay)
status, changed = call("PUT", "/api/v1/nutrition/profile", dict(save, weight=181), key)
check(status == 409 and changed["code"] == "IDEMPOTENCY_CONFLICT", "changed payload under the same key", changed)
status, header = call("PUT", "/api/v1/nutrition/profile", dict(save, operation_key=key + "-x"), "other")
check(status == 422 and header["details"]["field"] == "Idempotency-Key", "header mismatch", header)
status, stale = call("PUT", "/api/v1/nutrition/profile", dict(save, operation_key=key + "-stale"), key + "-stale")
check(status == 409 and stale["code"] == "REVISION_CONFLICT" and stale["resource"]["revision"] == 1 and stale["resource"]["target_kcal"] == 2763, "stale revision carries the stored plan", stale)
status, replaced = call("PUT", "/api/v1/nutrition/profile", dict(save, goal="muscle_gain", expected_revision=1, operation_key=key + "-b"), key + "-b")
check(status == 200 and replaced["revision"] == 2 and replaced["target_kcal"] == 3063, "replace 200", replaced)
status, read = call("GET", "/api/v1/nutrition/plan")
check(status == 200 and read == replaced, "read returns the saved plan", read)

status, export = call("GET", "/api/v1/export")
profile = export["nutrition"]["calculator_profile"]
check(status == 200 and export["schema_version"] == 1 and profile["goal"] == "muscle_gain" and profile["target_kcal"] == 3063 and profile["weight"] == 180, "export carries the saved plan", profile)

# Contract 1.12.0: a template item names its catalog food and the serving that logs its portion,
# so the existing entry and saved-meal routes log or save it.
import datetime
yesterday = (datetime.datetime.now(datetime.timezone.utc).date() - datetime.timedelta(days=1)).isoformat()
lunch_items = read["meal_templates"][0]["meals"][1]["items"]
check(all(i["catalog_food_id"] and i["serving"]["grams"] == i["grams"] for i in lunch_items), "items carry a catalog id and serving", lunch_items)
option_ids = {f["fdc_id"]: f["catalog_food_id"] for f in options["foods"]}
check(all(option_ids[i["fdc_id"]] == i["catalog_food_id"] for i in lunch_items), "options and items agree on catalog ids", lunch_items)
item = lunch_items[0]
entry_key = "smoke-mc-entry-" + run
status, logged = call("POST", "/api/v1/nutrition/days/" + yesterday + "/entries",
                      {"food": {"id": item["catalog_food_id"]}, "serving": item["serving"], "amount": 1, "section": "lunch", "operation_key": entry_key}, entry_key)
entry = (logged or {}).get("entry") or {}
check(status == 201 and entry.get("energy_kcal") == item["energy_kcal"] and entry.get("protein_g") == item["protein_g"] and entry.get("carbs_g") == item["carbs_g"] and entry.get("fat_g") == item["fat_g"],
      "a logged template item has the template's values", logged)
check(entry["food"]["source"] == "usda" and entry["section"] == "lunch", "logged as a USDA food under lunch", entry)
meal_key = "smoke-mc-meal-" + run
status, meal = call("POST", "/api/v1/nutrition/meals",
                    {"name": "Smoke calculator lunch " + run, "section": "lunch",
                     "items": [{"food": {"id": i["catalog_food_id"]}, "serving": i["serving"], "amount": 1} for i in lunch_items],
                     "operation_key": meal_key}, meal_key)
check(status == 201 and len(meal["items"]) == len(lunch_items), "a template meal saves as a saved meal", meal)
print("OK")
PY
)
if [ "$(echo "$mc_out" | tail -1)" = "OK" ]; then
  ok "macro calculator: options listed USDA foods and ranges; the worked example matched by hand; calculating stored nothing; the cycled week kept its carbohydrate total with protein and fat unchanged; exclusions were never served and a swap changed one meal; four invalid inputs named their field; save created, replayed, refused a changed payload, a header mismatch, and a stale revision with the stored plan; replace advanced the revision; read and export returned the saved plan; a template item logged through the entry route with the template's values and a template meal saved through the saved-meal route"
else
  bad "macro calculator acceptance failed" "$(echo "$mc_out" | tail -3 | head -c 600)"
fi

step "13b. A second user cannot read, change, or delete the first user's resources"
# Requires OTHER_USER_ID in auth.users. CI and smoke-toggle.sh seed it; a bare
# local run without the row skips this step with a notice, CI never does.
OTHER_USER_ID="${OTHER_USER_ID:-00000000-0000-0000-0000-000000000002}"
cross_out=$(python3 - "$API" "$USER_ID" "$OTHER_USER_ID" "$JWT_SECRET" <<'PY'
import base64, hashlib, hmac, json, sys, time, urllib.error, urllib.request
from datetime import date

api, owner, other, secret = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4].encode()

def b64(b): return base64.urlsafe_b64encode(b).rstrip(b"=").decode()
def token(sub):
    head = b64(json.dumps({"alg": "HS256", "typ": "JWT"}).encode())
    body = b64(json.dumps({"sub": sub, "iat": int(time.time()), "exp": int(time.time()) + 300}).encode())
    return f"{head}.{body}." + b64(hmac.new(secret, f"{head}.{body}".encode(), hashlib.sha256).digest())

def call(sub, method, path, payload=None, key=None):
    headers = {"Authorization": "Bearer " + token(sub), "Content-Type": "application/json"}
    if key: headers["Idempotency-Key"] = key
    data = json.dumps(payload).encode() if payload is not None else None
    req = urllib.request.Request(api + path, data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            return resp.status, resp.read().decode()
    except urllib.error.HTTPError as err:
        return err.code, err.read().decode()

status, _ = call(other, "GET", "/api/v1/settings")
if status == 401:
    print("SKIP second user is not seeded in auth.users"); sys.exit(0)

today, run = date.today().isoformat(), str(int(time.time()))
failures = []
def create(path, payload, key=None):
    status, body = call(owner, "POST", path, payload, key)
    if status not in (200, 201):
        failures.append(f"owner POST {path} = {status}"); return None
    return json.loads(body)["id"]

template = create("/api/v1/templates", {"name": "Smoke Owned", "type_id": "push", "subtype_id": "hypertrophy",
    "exercises": [{"name": "Smoke Press", "sort_order": 1, "sets": 3, "reps": 8}]})
program_key = "smoke-owned-program-" + run
program = create("/api/v1/programs", {"name": "Smoke Owned", "primary_goal": "strength", "roadmap": {}, "operation_key": program_key,
    "workouts": [{"name": "A", "sequence_position": 1, "exercises": [{"name": "Air Squat", "category": "legs",
    "modality": "strength", "exercise_order": 1, "target_sets": 2, "target_reps": 10}]}]}, program_key)
sport_key = "smoke-owned-sport-" + run
sport = create("/api/v1/sport-activities", {"date": today, "sport_id": "basketball", "sport_name": "Basketball",
    "duration_minutes": 30, "operation_key": sport_key}, sport_key)
session_key = "smoke-owned-session-" + run
session = create("/api/v1/workout-sessions", {"scheduled_workout_id": None, "date": today, "name": "Smoke Owned",
    "operation_key": session_key, "expected_revision": 0}, session_key)
if failures or None in (template, program, sport, session):
    print("FAIL " + "; ".join(failures or ["missing id"])); sys.exit(0)

owned = [f"/api/v1/templates/{template}", f"/api/v1/programs/{program}",
         f"/api/v1/sport-activities/{sport}", f"/api/v1/workout-sessions/{session}"]
before = {path: call(owner, "GET", path) for path in owned}
for path, (status, _) in before.items():
    if status != 200: failures.append(f"owner GET {path} = {status}")

# Reads and bodyless writes must be indistinguishable from a missing resource.
for method, path in [("GET", owned[0]), ("DELETE", owned[0]), ("GET", owned[1]), ("GET", owned[2]),
                     ("GET", owned[3])]:
    status, _ = call(other, method, path)
    if status != 404: failures.append(f"other {method} {path} = {status}, want 404")
# Writes with a body may be refused by validation first; they must never succeed.
for method, path, payload in [
    ("PUT", owned[0], {"name": "Taken", "type_id": "push", "subtype_id": "hypertrophy",
                       "exercises": [{"name": "Taken", "sort_order": 1, "sets": 1, "reps": 1}]}),
    ("PUT", owned[1], {"name": "Taken", "primary_goal": "strength", "roadmap": {}, "active": True, "expected_revision": 1,
                       "operation_key": "smoke-taken-" + run, "workouts": [{"name": "T", "sequence_position": 1,
                       "exercises": [{"name": "Taken", "category": "legs", "modality": "strength", "exercise_order": 1, "target_sets": 1}]}]}),
    ("PATCH", owned[3], {"name": "Taken", "expected_revision": 1}),
    ("POST", owned[2] + "/unlink", {"operation_key": "smoke-taken-unlink-" + run, "expected_revision": 1}),
]:
    status, _ = call(other, method, path, payload)
    if status not in (400, 404, 409, 422): failures.append(f"other {method} {path} = {status}, want a refusal")

# The second user's own lists must not contain the first user's rows.
for path, ident in [("/api/v1/templates", template), ("/api/v1/programs", program)]:
    status, body = call(other, "GET", path)
    if status != 200 or ident in body: failures.append(f"other GET {path} = {status} or lists the owner's row")

for path in owned:
    if call(owner, "GET", path) != before[path]: failures.append(f"{path} changed after the second user's requests")

print("FAIL " + "; ".join(failures) if failures else "OK")
PY
)
case "$cross_out" in
  OK) ok "second user got 404 or a refusal on every request; the first user's rows are unchanged" ;;
  SKIP*)
    if [ -n "${CI:-}" ]; then bad "cross-user step cannot run in CI" "$cross_out"
    else printf "  \033[33m-\033[0m skipped: %s\n" "${cross_out#SKIP }"; fi ;;
  *) bad "cross-user isolation failed" "$cross_out" ;;
esac

step "14. DELETE /api/v1/account returns 204 and clears the user's data"
resp=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" -X DELETE "$API/api/v1/account" "${auth[@]}")
if [ "$resp" = "204" ]; then
  # After deletion the user's templates must be gone (empty list or null).
  resp2=$(curl -s -o $SMOKE_TMP/smoke.body -w "%{http_code}" "$API/api/v1/templates" "${auth[@]}")
  body=$(cat $SMOKE_TMP/smoke.body)
  if [ "$resp2" = "200" ] && python3 -c "import json,sys; d=json.loads(sys.argv[1]); assert d in (None, [])" "$body" 2>/dev/null; then
    ok "account deleted; templates now empty (this also cleans up smoke data)"
  else
    bad "post-delete templates expected empty, got $resp2" "$(echo "$body" | head -c 200)"
  fi
else
  bad "DELETE /account expected 204, got $resp" "$(cat $SMOKE_TMP/smoke.body | head -c 200)"
fi

# ---------- summary ----------
printf "\n\033[1m%d passed, %d failed\033[0m\n" "$pass" "$fail"
[ "$fail" -eq 0 ] || exit 1
