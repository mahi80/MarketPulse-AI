#!/usr/bin/env bash
# End-to-end smoke test for backtest-v2 / walkforward-v2.
# Builds the Rust engine and Go API, seeds a demo dataset, exercises the HTTP
# API and validates reports against hand-checked numbers from
# architecture/BACKTEST_SPECIFICATION.md §3.3.
#
# Usage: scripts/smoke-backtest-v2.sh        (SMOKE_PORT=18100 by default)
set -euo pipefail
export PATH="$HOME/.cargo/bin:/usr/local/go/bin:$PATH"

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/.." && pwd)
PORT=${SMOKE_PORT:-18100}
DATA=${SMOKE_DATA:-${TMPDIR:-/tmp}/mp-smoke-$PORT}
AUTH_PORT=$((PORT + 1))
AUTHDATA="$DATA/authdata"
AUTH_PID=""
rm -rf "$DATA"
mkdir -p "$DATA"

cd "$ROOT/services/engine-rs"
cargo build --quiet
cd "$ROOT/services/api-go"
go build -o "$DATA/mp-api" ./cmd/api
go build -o "$DATA/mp-backup" ./cmd/backup
ENGINE="$ROOT/services/engine-rs/target/debug/mp-engine"

go run ./cmd/seed-demo -data "$DATA" -sessions 250 -end 2026-12-24 > "$DATA/seed.json"

ENGINE_BIN="$ENGINE" PORT="$PORT" DATA_DIR="$DATA" AUDIT_FILE="$DATA/audit.jsonl" \
  APP_VERSION=0.1.0-smoke "$DATA/mp-api" > "$DATA/api.log" 2>&1 &
API_PID=$!
trap 'kill $API_PID ${AUTH_PID:-} 2>/dev/null || true' EXIT

BASE="http://127.0.0.1:$PORT"
ready=0
for _ in $(seq 1 60); do
  if curl -sf "$BASE/healthz" >/dev/null 2>&1; then ready=1; break; fi
  sleep 0.25
done
if [ "$ready" != 1 ]; then
  echo "API did not become ready"; cat "$DATA/api.log"; exit 1
fi

get() { # path outfile
  curl -sS -o "$DATA/$2" -w '%{http_code}' "$BASE$1" > "$DATA/$2.status"
}
post() { # path infile outfile
  curl -sS -o "$DATA/$3" -w '%{http_code}' -X POST "$BASE$1" \
    -H 'Content-Type: application/json' --data-binary @"$DATA/$2" > "$DATA/$3.status"
}

get /api/v1/meta meta.json
get /readyz readyz.json
get /api/v1/bars bars.json

# 0b) Postgres-backed accounts and assistant are explicitly disabled without DATABASE_URL
cat > "$DATA/req_account.json" <<'JSON'
{"email":"smoke@example.com","name":"Smoke User","password":"smoke-password-123","tenant_name":"Smoke Desk"}
JSON
cat > "$DATA/req_account_login.json" <<'JSON'
{"email":"smoke@example.com","password":"smoke-password-123"}
JSON
cat > "$DATA/req_assistant_msg.json" <<'JSON'
{"conversation_id":"","content":"hello"}
JSON
cat > "$DATA/req_assistant_feedback.json" <<'JSON'
{"rating":"up","reason":"smoke"}
JSON
post /api/v1/account/register req_account.json res_account_register.json
post /api/v1/account/login req_account_login.json res_account_login.json
get /api/v1/account/me account_me.json
get /api/v1/assistant/conversations assistant_convs.json
get /api/v1/assistant/memory assistant_memory.json
post /api/v1/assistant/messages req_assistant_msg.json res_assistant_msg.json
post /api/v1/assistant/messages/msg-20260101T000000Z-deadbeef/feedback req_assistant_feedback.json res_assistant_feedback.json

# 1) stored symbol, auto schedule, 5% participation cap
cat > "$DATA/req_run1.json" <<'JSON'
{"symbol":"SIMNIFTY","strategy":{"type":"ema_cross","fast":5,"slow":13,"qty":75},
 "config":{"initial_equity":500000,"slippage_bps":1.0,"segment":"futures",
           "cost_schedule":"auto","max_participation_pct":5}}
JSON
post /api/v1/backtests req_run1.json res_run1.json

# 2) same run with a tight 0.01% cap (15 units/bar → 5 entry fills)
cat > "$DATA/req_run2.json" <<'JSON'
{"symbol":"SIMNIFTY","strategy":{"type":"ema_cross","fast":5,"slow":13,"qty":75},
 "config":{"initial_equity":500000,"slippage_bps":1.0,"segment":"futures",
           "cost_schedule":"auto","max_participation_pct":0.01}}
JSON
post /api/v1/backtests req_run2.json res_run2.json

# 3) pinned 2024-10 schedule + zero-brokerage override
cat > "$DATA/req_run3.json" <<'JSON'
{"symbol":"SIMNIFTY","strategy":{"type":"ema_cross","fast":5,"slow":13,"qty":75},
 "config":{"initial_equity":500000,"slippage_bps":1.0,"segment":"futures",
           "cost_schedule":"nse-fno-2024-10","max_participation_pct":5,
           "cost_overrides":{"brokerage_per_order":0}}}
JSON
post /api/v1/backtests req_run3.json res_run3.json

# 4) inline contract mode: expiry settlement + lot-size revision
cat > "$DATA/req_run4.json" <<'JSON'
{"bars":[
  {"ts":1777261500,"open":100,"high":101,"low":99,"close":100,"volume":100000},
  {"ts":1777283100,"open":100.5,"high":102,"low":100,"close":102,"volume":100000},
  {"ts":1777347900,"open":103,"high":104,"low":102,"close":103,"volume":100000},
  {"ts":1777369500,"open":103.5,"high":105,"low":103,"close":104,"volume":100000}],
 "strategy":{"type":"buy_and_hold"},
 "config":{"initial_equity":500000,"slippage_bps":0,"segment":"futures","close_at_end":false,
           "cost_schedule":"auto","max_participation_pct":5,
           "contract":{"expiry":"2026-04-28","lots":2,"lot_size":50,
                       "lot_changes":[{"from":"2026-04-27","lot_size":60}]}}}
JSON
post /api/v1/backtests req_run4.json res_run4.json

# 4b) doc hand-check: 4 options bars dated 2026-04-27 IST, buy_and_hold qty 10
cat > "$DATA/req_hand.json" <<'JSON'
{"bars":[
  {"ts":1777261500,"open":100,"high":101,"low":99,"close":100,"volume":1000},
  {"ts":1777262400,"open":100,"high":103,"low":99,"close":102,"volume":1000},
  {"ts":1777263300,"open":102,"high":106,"low":101,"close":105,"volume":1000},
  {"ts":1777264200,"open":105,"high":111,"low":104,"close":110,"volume":1000}],
 "strategy":{"type":"buy_and_hold","qty":10},
 "config":{"initial_equity":100000,"slippage_bps":0,"segment":"options","close_at_end":true}}
JSON
post /api/v1/backtests req_hand.json res_hand.json

# 5) validation errors (all 400), derived from the contract request
sed 's/"expiry":"2026-04-28"/"expiry":"2026-04-27"/' "$DATA/req_run4.json" > "$DATA/req_err_expiry.json"
sed 's/"strategy":{"type":"buy_and_hold"}/"strategy":{"type":"buy_and_hold","qty":10}/' "$DATA/req_run4.json" > "$DATA/req_err_strat_qty.json"
sed 's/"initial_equity":500000,/"initial_equity":500000,"qty":10,/' "$DATA/req_run4.json" > "$DATA/req_err_cfg_qty.json"
sed 's/"lot_changes":\[{"from":"2026-04-27","lot_size":60}\]/"lot_changes":[{"from":"2026-04-27","lot_size":60},{"from":"2026-04-20","lot_size":55}]/' "$DATA/req_run4.json" > "$DATA/req_err_lot_order.json"
sed 's/"cost_schedule":"auto"/"cost_schedule":"nse-fno-1999-01"/' "$DATA/req_run4.json" > "$DATA/req_err_schedule.json"
sed 's/"max_participation_pct":5/"max_participation_pct":0/' "$DATA/req_run4.json" > "$DATA/req_err_participation.json"
sed 's/"cost_overrides":{[^}]*}/"cost_overrides":{"gst":1.5}/' "$DATA/req_run3.json" > "$DATA/req_err_override.json"
for e in expiry strat_qty cfg_qty lot_order schedule participation override; do
  post /api/v1/backtests "req_err_$e.json" "res_err_$e.json"
done

# 5b) walk-forward v2 with cost/liquidity passthrough
cat > "$DATA/req_wf.json" <<'JSON'
{"symbol":"SIMNIFTY","config":{"qty":75,"initial_equity":500000,"slippage_bps":1.0,
  "segment":"futures","cost_schedule":"auto","max_participation_pct":5},
 "walkforward":{"train_bars":60,"test_bars":30,"fast_grid":[3,5],"slow_grid":[13,21]}}
JSON
post /api/v1/walkforward req_wf.json res_wf.json

cat > "$DATA/req_wf_contract.json" <<'JSON'
{"symbol":"SIMNIFTY","config":{"segment":"futures",
  "contract":{"expiry":"2026-12-24","lots":1,"lot_size":65}},
 "walkforward":{"train_bars":60,"test_bars":30,"fast_grid":[3,5],"slow_grid":[13,21]}}
JSON
post /api/v1/walkforward req_wf_contract.json res_err_wf_contract.json

# 5c) commodity (MCX) runs: non-agri futures/options, agri futures, expiry settlement
# CRUDEOIL lot = 100 bbl: buy @6,000 → sell @6,100, 22:00 IST bar (after NSE close)
cat > "$DATA/req_mcx_fut.json" <<'JSON'
{"bars":[
  {"ts":1777261500,"open":6000,"high":6010,"low":5990,"close":6000,"volume":100000},
  {"ts":1777262400,"open":6000,"high":6060,"low":6000,"close":6050,"volume":100000},
  {"ts":1777307400,"open":6050,"high":6110,"low":6040,"close":6100,"volume":100000}],
 "strategy":{"type":"buy_and_hold","qty":100},
 "config":{"initial_equity":500000,"slippage_bps":0,"segment":"futures","exchange":"MCX",
           "close_at_end":true,"cost_schedule":"mcx-com-2026-04","max_participation_pct":5}}
JSON
post /api/v1/backtests req_mcx_fut.json res_mcx_fut.json

# MCX options: premium 50 × 100 buy → 80 × 100 sell (CTT 0.05% of premium on sell)
cat > "$DATA/req_mcx_opt.json" <<'JSON'
{"bars":[
  {"ts":1777261500,"open":50,"high":51,"low":49,"close":50,"volume":100000},
  {"ts":1777262400,"open":50,"high":62,"low":50,"close":60,"volume":100000},
  {"ts":1777307400,"open":60,"high":82,"low":60,"close":80,"volume":100000}],
 "strategy":{"type":"buy_and_hold","qty":100},
 "config":{"initial_equity":500000,"slippage_bps":0,"segment":"options","exchange":"MCX",
           "close_at_end":true,"cost_schedule":"auto","max_participation_pct":5}}
JSON
post /api/v1/backtests req_mcx_opt.json res_mcx_opt.json

# MCX agri futures: CTT exempt, SEBI fee ₹1/crore, 16:00 IST bar inside the 17:00 agri close
cat > "$DATA/req_mcx_agri.json" <<'JSON'
{"bars":[
  {"ts":1777261500,"open":6000,"high":6010,"low":5990,"close":6000,"volume":100000},
  {"ts":1777262400,"open":6000,"high":6060,"low":6000,"close":6050,"volume":100000},
  {"ts":1777285800,"open":6050,"high":6110,"low":6040,"close":6100,"volume":100000}],
 "strategy":{"type":"buy_and_hold","qty":100},
 "config":{"initial_equity":500000,"slippage_bps":0,"segment":"futures","exchange":"MCX",
           "commodity_class":"agri","close_at_end":true,"cost_schedule":"auto",
           "max_participation_pct":5}}
JSON
post /api/v1/backtests req_mcx_agri.json res_mcx_agri.json

# MCX contract mode: expiry 2026-04-28 settles at 23:30 IST, so a 22:00 IST expiry-day bar is valid
cat > "$DATA/req_mcx_contract.json" <<'JSON'
{"bars":[
  {"ts":1777261500,"open":6000,"high":6010,"low":5990,"close":6000,"volume":100000},
  {"ts":1777365000,"open":6000,"high":6060,"low":6000,"close":6050,"volume":100000},
  {"ts":1777393800,"open":6050,"high":6110,"low":6040,"close":6100,"volume":100000}],
 "strategy":{"type":"buy_and_hold"},
 "config":{"initial_equity":500000,"slippage_bps":0,"segment":"futures","exchange":"MCX",
           "close_at_end":false,"cost_schedule":"auto","max_participation_pct":5,
           "contract":{"expiry":"2026-04-28","lots":1,"lot_size":100}}}
JSON
post /api/v1/backtests req_mcx_contract.json res_mcx_contract.json

# MCX validation errors (all 400)
sed 's/"cost_schedule":"mcx-com-2026-04"/"cost_schedule":"nse-fno-2026-04"/' "$DATA/req_mcx_fut.json" > "$DATA/req_err_mcx_nse_sched.json"
sed 's/"exchange":"MCX"/"exchange":"NSE"/' "$DATA/req_mcx_fut.json" > "$DATA/req_err_nse_mcx_sched.json"
sed 's/"cost_schedule":"auto"/"cost_schedule":"mcx-com-2026-04"/' "$DATA/req_mcx_agri.json" > "$DATA/req_err_mcx_agri_sched.json"
sed 's/"exchange":"MCX"/"exchange":"NSE"/' "$DATA/req_mcx_agri.json" > "$DATA/req_err_mcx_class_on_nse.json"
sed 's/"exchange":"MCX"/"exchange":"NYSE"/' "$DATA/req_mcx_fut.json" > "$DATA/req_err_mcx_exchange.json"
sed 's/"commodity_class":"agri"/"commodity_class":"energy"/' "$DATA/req_mcx_agri.json" > "$DATA/req_err_mcx_class_unknown.json"
sed 's/"exchange":"MCX"/"exchange":"NSE"/' "$DATA/req_mcx_contract.json" > "$DATA/req_err_mcx_expiry_nse.json"
for e in mcx_nse_sched nse_mcx_sched mcx_agri_sched mcx_class_on_nse mcx_exchange mcx_class_unknown mcx_expiry_nse; do
  post /api/v1/backtests "req_err_$e.json" "res_err_$e.json"
done

# 5d) MCX calendar + instrument reference data
get "/api/v1/calendar/day?date=2026-04-27&exchange=MCX" cal_mcx_day.json
get "/api/v1/calendar/day?date=2026-04-27&exchange=MCX&category=agri" cal_mcx_agri_day.json
get "/api/v1/calendar/sessions?from=2026-04-27&to=2026-04-28&exchange=MCX&category=agri" cal_mcx_agri_sessions.json
get "/api/v1/calendar/day?date=2026-04-27&exchange=NSE&category=agri" cal_err_nse_cat.json
get "/api/v1/calendar/day?date=2026-04-27&exchange=NYSE" cal_err_exchange.json
get "/api/v1/instruments?exchange=MCX&type=commodity" inst_mcx.json
get "/api/v1/instruments/gold" inst_gold.json

# 5e) licensed dataset ingestion (manifest + vendor files, multipart)
mkdir -p "$DATA/ingest"
cat > "$DATA/ingest/eod_cash_2d.csv" <<'CSV'
TradDt,TckrSymb,SctySrs,OpnPric,HghPric,LwPric,ClsPric,TtlTradgVol,FinInstrmNm
2026-04-27,RELIANCE,EQ,2850,2900,2840,2890.50,5000000,Reliance Industries
2026-04-27,TCS,EQ,3800,3850,3790,3820,200000,Tata Consultancy Services
2026-04-28,RELIANCE,EQ,2900,2950,2880,2940.25,1500000,Reliance Industries
CSV
cat > "$DATA/ingest/mcx_agri.csv" <<'CSV'
DATE,SYMBOL,OPEN,HIGH,LOW,CLOSE,VOLUME
28-04-2026,CRUDEOIL,6000,6100,5950,6050,"1,25,000"
CSV
cat > "$DATA/ingest/eod_bad.csv" <<'CSV'
TradDt,TckrSymb,SctySrs,OpnPric,HghPric,LwPric,ClsPric,TtlTradgVol
2026-04-26,RELIANCE,EQ,100,101,99,100,10
CSV
cat > "$DATA/ingest/manifest_nse.json" <<'JSON'
{"manifest_version":1,"source":"nse-bhavcopy-fixture","dataset":"eod-cash","licence":"smoke-fixture-only",
 "entitlement":"delayed-eod","as_of":"2026-04-28 18:00","exchange":"NSE","format":"nse-udiff-eod",
 "filters":[{"column":"SctySrs","values":["EQ"]}],"files":[{"path":"eod_cash_2d.csv"}]}
JSON
cat > "$DATA/ingest/manifest_mcx.json" <<'JSON'
{"manifest_version":1,"source":"mcx-vendor-fixture","dataset":"eod-agri","licence":"smoke-fixture-only",
 "entitlement":"delayed-eod","as_of":"2026-04-28","exchange":"MCX","commodity_class":"agri","format":"column-map",
 "columns":{"symbol":"SYMBOL","date":"DATE","open":"OPEN","high":"HIGH","low":"LOW","close":"CLOSE","volume":"VOLUME"},
 "files":[{"path":"mcx_agri.csv"}]}
JSON
cat > "$DATA/ingest/manifest_nse_bad.json" <<'JSON'
{"manifest_version":1,"source":"nse-bhavcopy-fixture","dataset":"eod-cash","licence":"smoke-fixture-only",
 "entitlement":"delayed-eod","as_of":"2026-04-28","exchange":"NSE","format":"nse-udiff-eod",
 "files":[{"path":"eod_bad.csv"}]}
JSON
ingest() { # query manifest outfile file...
  local q="$1" man="$2" out="$3"; shift 3
  local args=(-sS -o "$DATA/$out" -w '%{http_code}' -X POST "$BASE/api/v1/ingestions$q" -F "manifest=<$DATA/ingest/$man")
  for f in "$@"; do args+=(-F "files=@$DATA/ingest/$f"); done
  curl "${args[@]}" > "$DATA/$out.status"
}
ingest "?dry_run=true" manifest_nse.json ing_dry.json eod_cash_2d.csv
get /api/v1/bars/RELIANCE ing_rel_before.json
ingest "" manifest_nse.json ing_apply.json eod_cash_2d.csv
ingest "" manifest_nse.json ing_rerun.json eod_cash_2d.csv
ingest "" manifest_mcx.json ing_mcx.json mcx_agri.csv
ingest "" manifest_nse_bad.json ing_bad.json eod_bad.csv
get /api/v1/ingestions ing_list.json
ING_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["receipt_id"])' "$DATA/ing_apply.json")
get "/api/v1/ingestions/$ING_ID" ing_receipt.json
get /api/v1/bars/RELIANCE ing_rel.json
get /api/v1/bars/CRUDEOIL ing_crude.json

# 6) fetch the persisted runs 1 and 4 and the CSV/JSON exports of run 1
RUN1=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["run_id"])' "$DATA/res_run1.json")
RUN4=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["run_id"])' "$DATA/res_run4.json")
get "/api/v1/backtests/$RUN1" run1_persisted.json
get "/api/v1/backtests/$RUN4" run4_persisted.json
get "/api/v1/backtests/$RUN1/export?format=csv" run1_trades.csv
get "/api/v1/backtests/$RUN1/export?format=json" run1_export.json

# 6b) broker tradebook import + reconciliation against run 1
python3 - "$DATA/run1_persisted.json" "$DATA/tradebook.csv" <<'PY'
import json, sys
run = json.load(open(sys.argv[1]))
t = run["report"]["trades"][0]
lines = ["symbol,trade_type,quantity,price,trade_id,order_id,order_execution_time"]
lines.append(f"SIMNIFTY,buy,{t['qty']},{t['entry_price'] + 1},T1,O1,{t['entry_ts']}")
lines.append(f"SIMNIFTY,sell,{t['qty']},{t['exit_price'] - 0.25},T2,O2,{t['exit_ts']}")
lines.append(f"SIMNIFTY,buy,{t['qty']},{t['entry_price'] + 1},T1,O1,{t['entry_ts']}")
lines.append("TCS,buy,1,3800,T3,O3,1777261500")
open(sys.argv[2], "w").write("\n".join(lines) + "\n")
PY
curl -sS -o "$DATA/tb_import.json" -w '%{http_code}' -X POST \
  "$BASE/api/v1/tradebooks?source=smoke-broker&file_name=tradebook.csv" \
  -H 'Content-Type: text/csv' --data-binary @"$DATA/tradebook.csv" > "$DATA/tb_import.json.status"
TB_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["import_id"])' "$DATA/tb_import.json")
get /api/v1/tradebooks tb_list.json
get "/api/v1/tradebooks/$TB_ID" tb_get.json
python3 - "$DATA/req_reconcile.json" "$RUN1" "$TB_ID" <<'PY'
import json, sys
json.dump({"run_id": sys.argv[2], "import_id": sys.argv[3]}, open(sys.argv[1], "w"))
PY
post /api/v1/reconcile req_reconcile.json res_reconcile.json

# 6b2) broker tradebook carrying charges + net P&L reconciliation against run 1
python3 - "$DATA/run1_persisted.json" "$DATA/tradebook_charges.csv" <<'PY'
import json, sys
run = json.load(open(sys.argv[1]))
t = run["report"]["trades"][0]
lines = ["symbol,trade_type,quantity,price,trade_id,order_id,order_execution_time,brokerage,stt,exchange_charges,stamp_duty,sebi_fee,gst,total_charges"]
lines.append(f"SIMNIFTY,buy,{t['qty']},{t['entry_price'] + 1},T1,O1,{t['entry_ts']},5,0,2,1,0.1,1.26,9.36")
lines.append(f"SIMNIFTY,sell,{t['qty']},{t['exit_price'] - 0.25},T2,O2,{t['exit_ts']},5,7,2,0,0.1,1.26,15.36")
lines.append(f"SIMNIFTY,buy,{t['qty']},{t['entry_price'] + 1},T1,O1,{t['entry_ts']},5,0,2,1,0.1,1.26,9.36")
lines.append("TCS,buy,1,3800,T3,O3,1777261500,,,,,,,")
open(sys.argv[2], "w").write("\n".join(lines) + "\n")
PY
curl -sS -o "$DATA/tb_import_charges.json" -w '%{http_code}' -X POST \
  "$BASE/api/v1/tradebooks?source=smoke-broker&file_name=tradebook_charges.csv" \
  -H 'Content-Type: text/csv' --data-binary @"$DATA/tradebook_charges.csv" > "$DATA/tb_import_charges.json.status"
TB2_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["import_id"])' "$DATA/tb_import_charges.json")
get "/api/v1/tradebooks/$TB2_ID" tb_get_charges.json
python3 - "$DATA/req_reconcile_charges.json" "$RUN1" "$TB2_ID" <<'PY'
import json, sys
json.dump({"run_id": sys.argv[2], "import_id": sys.argv[3]}, open(sys.argv[1], "w"))
PY
post /api/v1/reconcile req_reconcile_charges.json res_reconcile_charges.json

# 6b3) evidence-linked execution review (frozen reconcile evidence + editable notes)
python3 - "$DATA/req_review.json" "$RUN1" "$TB2_ID" <<'PY'
import json, sys
json.dump({
    "run_id": sys.argv[2],
    "import_id": sys.argv[3],
    "title": "SIMNIFTY charges review",
    "hypothesis": "Charges stay near the modelled schedule",
    "tags": ["charges", "Charges", " smoke "],
}, open(sys.argv[1], "w"))
PY
post /api/v1/reviews req_review.json res_review.json
REVIEW_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["review"]["id"])' "$DATA/res_review.json")
get /api/v1/reviews rv_list.json
get "/api/v1/reviews/$REVIEW_ID" rv_get.json
python3 - "$DATA/req_review_update.json" <<'PY'
import json, sys
json.dump({
    "title": "SIMNIFTY charges review (edited)",
    "hypothesis": "Charges stay near the modelled schedule",
    "lesson": "Slippage and statutory charges both hit net P&L",
    "tags": ["charges", "net"],
}, open(sys.argv[1], "w"))
PY
curl -sS -o "$DATA/res_review_update.json" -w '%{http_code}' -X PUT "$BASE/api/v1/reviews/$REVIEW_ID" \
  -H 'Content-Type: application/json' --data-binary @"$DATA/req_review_update.json" > "$DATA/res_review_update.json.status"
python3 - "$DATA/req_review_bad.json" <<'PY'
import json, sys
json.dump({"run_id": "spoofed", "title": "x"}, open(sys.argv[1], "w"))
PY
curl -sS -o "$DATA/res_review_bad.json" -w '%{http_code}' -X PUT "$BASE/api/v1/reviews/$REVIEW_ID" \
  -H 'Content-Type: application/json' --data-binary @"$DATA/req_review_bad.json" > "$DATA/res_review_bad.json.status"
python3 - "$DATA/req_review_missing_run.json" "$TB2_ID" <<'PY'
import json, sys
json.dump({"run_id": "run-missing", "import_id": sys.argv[2]}, open(sys.argv[1], "w"))
PY
python3 - "$DATA/req_review_missing_import.json" "$RUN1" <<'PY'
import json, sys
json.dump({"run_id": sys.argv[2], "import_id": "tb-20260101T000000Z-00000000"}, open(sys.argv[1], "w"))
PY
post /api/v1/reviews req_review_missing_run.json res_review_missing_run.json
post /api/v1/reviews req_review_missing_import.json res_review_missing_import.json
get "/api/v1/reviews/rv-20260101T000000Z-deadbeef" rv_missing.json
curl -sS -o "$DATA/res_review_delete.json" -w '%{http_code}' -X DELETE "$BASE/api/v1/reviews/$REVIEW_ID" > "$DATA/res_review_delete.json.status"
get "/api/v1/reviews/$REVIEW_ID" rv_after_delete.json

# 6b4) watchlists (named research symbol lists, normalised and revisioned)
python3 - "$DATA/req_watchlist.json" <<'PY'
import json, sys
json.dump({
    "name": "  F&O Focus ",
    "description": " liquid index + single stock ",
    "symbols": [" simnifty ", "NIFTY", "SIMNIFTY", ""],
}, open(sys.argv[1], "w"))
PY
post /api/v1/watchlists req_watchlist.json res_watchlist.json
WATCHLIST_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["watchlist"]["id"])' "$DATA/res_watchlist.json")
get /api/v1/watchlists wl_list.json
get "/api/v1/watchlists/$WATCHLIST_ID" wl_get.json
python3 - "$DATA/req_watchlist_update.json" <<'PY'
import json, sys
json.dump({
    "name": "F&O Core",
    "description": "edited",
    "symbols": ["SIMNIFTY", "BANKNIFTY", "simnifty"],
}, open(sys.argv[1], "w"))
PY
curl -sS -o "$DATA/res_watchlist_update.json" -w '%{http_code}' -X PUT "$BASE/api/v1/watchlists/$WATCHLIST_ID" \
  -H 'Content-Type: application/json' --data-binary @"$DATA/req_watchlist_update.json" > "$DATA/res_watchlist_update.json.status"
python3 - "$DATA/req_watchlist_bad_symbol.json" <<'PY'
import json, sys
json.dump({"symbols": ["BAD/SYM"]}, open(sys.argv[1], "w"))
PY
curl -sS -o "$DATA/res_watchlist_bad_symbol.json" -w '%{http_code}' -X PUT "$BASE/api/v1/watchlists/$WATCHLIST_ID" \
  -H 'Content-Type: application/json' --data-binary @"$DATA/req_watchlist_bad_symbol.json" > "$DATA/res_watchlist_bad_symbol.json.status"
python3 - "$DATA/req_watchlist_spoof.json" <<'PY'
import json, sys
json.dump({"name": "Spoof", "id": "wl-fake", "actor": "spoofed"}, open(sys.argv[1], "w"))
PY
post /api/v1/watchlists req_watchlist_spoof.json res_watchlist_spoof.json
python3 - "$DATA/req_watchlist_tmp.json" <<'PY'
import json, sys
json.dump({"name": "Temp List", "symbols": ["TATAMOTORS"]}, open(sys.argv[1], "w"))
PY
post /api/v1/watchlists req_watchlist_tmp.json res_watchlist_tmp.json
WATCHLIST_TMP_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["watchlist"]["id"])' "$DATA/res_watchlist_tmp.json")
curl -sS -o "$DATA/res_watchlist_delete.json" -w '%{http_code}' -X DELETE "$BASE/api/v1/watchlists/$WATCHLIST_TMP_ID" > "$DATA/res_watchlist_delete.json.status"
get "/api/v1/watchlists/$WATCHLIST_TMP_ID" wl_after_delete.json

# 6c) regime attribution for run 1 (re-runs the regime classifier on the stored bars)
get "/api/v1/backtests/$RUN1/attribution" run1_attribution.json
get "/api/v1/backtests/does-not-exist/attribution" attr_missing.json

# 6d) readiness probes + backup/verify/restore of local persistence and audit log
BK="$DATA/backup"
mkdir -p "$BK/src/data"
for store in bars runs journal reviews tradebooks ingestions instruments watchlists; do
  if [ -d "$DATA/$store" ]; then cp -R "$DATA/$store" "$BK/src/data/"; fi
done
if [ -f "$DATA/holidays.txt" ]; then cp "$DATA/holidays.txt" "$BK/src/data/"; fi
cp "$DATA/audit.jsonl" "$BK/src/audit.jsonl"
"$DATA/mp-backup" create -data "$BK/src/data" -audit "$BK/src/audit.jsonl" \
  -out "$BK/persistence.tar.gz" -version 0.1.0-smoke > "$BK/create.json"
"$DATA/mp-backup" verify -in "$BK/persistence.tar.gz" > "$BK/verify.json"
"$DATA/mp-backup" restore -in "$BK/persistence.tar.gz" -dest "$BK/restored" > "$BK/restore.json"
# compare regular files byte for byte (empty directories such as reviews/ are not archived)
python3 - "$BK/src/data" "$BK/restored/data" <<'PY'
import os, sys
def files(root):
    out = {}
    for dirpath, _, names in os.walk(root):
        for n in names:
            p = os.path.join(dirpath, n)
            with open(p, "rb") as f:
                out[os.path.relpath(p, root).replace(os.sep, "/")] = f.read()
    return out
a, b = files(sys.argv[1]), files(sys.argv[2])
if a != b:
    print("restored data mismatch:", sorted(set(a) ^ set(b)), [k for k in a if k in b and a[k] != b[k]])
    sys.exit(1)
PY
cmp "$BK/src/audit.jsonl" "$BK/restored/audit.jsonl"
# tamper one payload byte per data file (manifest untouched): verify and restore must fail
python3 - "$BK/persistence.tar.gz" "$BK/tampered.tar.gz" <<'PY'
import io, sys, tarfile
src, dst = sys.argv[1], sys.argv[2]
with tarfile.open(src, "r:gz") as tin, tarfile.open(dst, "w:gz") as tout:
    for m in tin.getmembers():
        data = tin.extractfile(m).read()
        if m.name.startswith("data/") and len(data) > 0:
            data = data[:-1] + bytes([data[-1] ^ 0x01])
        ti = tarfile.TarInfo(m.name)
        ti.size = len(data)
        ti.mode = 0o644
        ti.mtime = int(m.mtime)
        tout.addfile(ti, io.BytesIO(data))
PY
set +e
"$DATA/mp-backup" verify -in "$BK/tampered.tar.gz" > "$BK/tamper_verify.out" 2> "$BK/tamper_verify.err"
echo $? > "$BK/tamper_verify.status"
"$DATA/mp-backup" restore -in "$BK/tampered.tar.gz" -dest "$BK/tampered_restore" > "$BK/tamper_restore.out" 2> "$BK/tamper_restore.err"
echo $? > "$BK/tamper_restore.status"
"$DATA/mp-backup" restore -in "$BK/persistence.tar.gz" -dest "$BK/restored" > "$BK/existing_restore.out" 2> "$BK/existing_restore.err"
echo $? > "$BK/existing_restore.status"
"$DATA/mp-backup" create -data "$BK/src/data" -out "$BK/persistence.tar.gz" > "$BK/overwrite.out" 2> "$BK/overwrite.err"
echo $? > "$BK/overwrite.status"
set -e

# 6e) API-key authentication: scoped access, actor attribution, fail-closed startup
mkdir -p "$AUTHDATA"
ENGINE_BIN="$ENGINE" PORT="$AUTH_PORT" DATA_DIR="$AUTHDATA" AUDIT_FILE="$AUTHDATA/audit.jsonl" \
  APP_VERSION=0.1.0-smoke APP_ENV=test \
  API_KEYS='reader:read:read-secret-0123456789,trader:write:write-secret-0123456789' \
  "$DATA/mp-api" > "$AUTHDATA/api.log" 2>&1 &
AUTH_PID=$!
AUTH_BASE="http://127.0.0.1:$AUTH_PORT"
auth_ready=0
for _ in $(seq 1 60); do
  if curl -sf "$AUTH_BASE/healthz" >/dev/null 2>&1; then auth_ready=1; break; fi
  sleep 0.25
done
if [ "$auth_ready" != 1 ]; then
  echo "authenticated API did not become ready"; cat "$AUTHDATA/api.log"; exit 1
fi

auth_get() { # path header outfile
  local path=$1 header=$2 out=$3
  local args=(-sS -o "$AUTHDATA/$out" -D "$AUTHDATA/$out.headers" -w '%{http_code}' "$AUTH_BASE$path")
  if [ -n "$header" ]; then args+=(-H "$header"); fi
  curl "${args[@]}" > "$AUTHDATA/$out.status"
}
auth_post_json() { # path header infile outfile
  local path=$1 header=$2 infile=$3 out=$4
  curl -sS -o "$AUTHDATA/$out" -D "$AUTHDATA/$out.headers" -w '%{http_code}' -X POST "$AUTH_BASE$path" \
    -H "$header" -H 'Content-Type: application/json' --data-binary @"$AUTHDATA/$infile" > "$AUTHDATA/$out.status"
}

auth_get /healthz "" auth_health.json
auth_get /readyz "" auth_readyz.json
auth_get /api/v1/meta "" meta_missing.json
auth_get /api/v1/meta "Authorization: Bearer wrong-secret-0123456789" meta_bad.json
auth_get /api/v1/meta "Authorization: Bearer read-secret-0123456789" meta_reader.json
auth_get /api/v1/meta "X-API-Key: write-secret-0123456789" meta_writer.json

cat > "$AUTHDATA/journal.json" <<'JSON'
{"symbol":"NIFTY","side":"long","thesis":"smoke auth attribution"}
JSON
auth_post_json /api/v1/journal "Authorization: Bearer read-secret-0123456789" journal.json journal_reader.json
auth_post_json /api/v1/journal "X-API-Key: write-secret-0123456789" journal.json journal_writer.json

# Public account signup/login must bypass API-key auth and report 503 without DATABASE_URL.
cat > "$AUTHDATA/account.json" <<'JSON'
{"email":"smoke@example.com","name":"Smoke User","password":"smoke-password-123","tenant_name":"Smoke Desk"}
JSON
curl -sS -o "$AUTHDATA/account_register.json" -D "$AUTHDATA/account_register.json.headers" -w '%{http_code}' \
  -X POST "$AUTH_BASE/api/v1/account/register" -H 'Content-Type: application/json' \
  --data-binary @"$AUTHDATA/account.json" > "$AUTHDATA/account_register.json.status"
curl -sS -o "$AUTHDATA/account_login.json" -D "$AUTHDATA/account_login.json.headers" -w '%{http_code}' \
  -X POST "$AUTH_BASE/api/v1/account/login" -H 'Content-Type: application/json' \
  --data-binary @"$AUTHDATA/account.json" > "$AUTHDATA/account_login.json.status"

cat > "$AUTHDATA/book.csv" <<'CSV'
symbol,trade_type,quantity,price,trade_id,order_id,order_execution_time
RELIANCE,buy,10,101,T1,O1,2026-04-27 09:20:05
RELIANCE,sell,10,105.5,T2,O2,2026-04-27 15:20:05
CSV
curl -sS -o "$AUTHDATA/tb_import.json" -D "$AUTHDATA/tb_import.json.headers" -w '%{http_code}' \
  -X POST "$AUTH_BASE/api/v1/tradebooks?source=smoke&file_name=book.csv" \
  -H 'Authorization: Bearer write-secret-0123456789' -H 'Content-Type: text/csv' \
  --data-binary @"$AUTHDATA/book.csv" > "$AUTHDATA/tb_import.json.status"
auth_get /api/v1/tradebooks "Authorization: Bearer read-secret-0123456789" tb_list.json

# Startup must fail closed: production without keys, and malformed API_KEYS.
mkdir -p "$AUTHDATA/fail_prod" "$AUTHDATA/fail_bad"
set +e
timeout 5 env ENGINE_BIN="$ENGINE" APP_VERSION=0.1.0-smoke APP_ENV=production PORT="$((AUTH_PORT + 1))" \
  DATA_DIR="$AUTHDATA/fail_prod" AUDIT_FILE="$AUTHDATA/fail_prod/audit.jsonl" \
  "$DATA/mp-api" > "$AUTHDATA/fail_prod.out" 2>&1
echo $? > "$AUTHDATA/fail_prod.out.status"
timeout 5 env ENGINE_BIN="$ENGINE" APP_VERSION=0.1.0-smoke APP_ENV=test PORT="$((AUTH_PORT + 1))" \
  DATA_DIR="$AUTHDATA/fail_bad" AUDIT_FILE="$AUTHDATA/fail_bad/audit.jsonl" \
  API_KEYS='reader:read:short' "$DATA/mp-api" > "$AUTHDATA/fail_bad.out" 2>&1
echo $? > "$AUTHDATA/fail_bad.out.status"
set -e

# 7) assertions
python3 - "$DATA" <<'PY'
import json, os, sys

DATA = sys.argv[1]
fails = []
passes = 0

def load(name):
    with open(os.path.join(DATA, name), encoding="utf-8") as f:
        return json.load(f)

def status(name):
    with open(os.path.join(DATA, name + ".status"), encoding="utf-8") as f:
        return int(f.read().strip())

def check(name, cond, detail=""):
    global passes
    if cond:
        passes += 1
        print("PASS", name)
    else:
        fails.append(name)
        print("FAIL", name, detail)

def close(a, b, tol=1e-6):
    return abs(a - b) <= tol

# meta + bars
meta = load("meta.json")
check("meta.backtest_enabled", status("meta.json") == 200 and meta.get("backtest_enabled") is True)
check("meta.auth_disabled", meta.get("auth_enabled") is False and "actor" not in meta and "scope" not in meta, str(meta))
check("meta.accounts_disabled", meta.get("accounts_enabled") is False and meta.get("assistant_enabled") is False
      and meta.get("llm_configured") is False and meta.get("stt_enabled") is False, str(meta))
rdz = load("readyz.json")
ready_checks = rdz.get("checks", [])
ready_auth = next((c for c in ready_checks if c.get("name") == "auth"), {})
check("readyz.ready", status("readyz.json") == 200 and rdz.get("status") == "ready"
      and rdz.get("version") == "0.1.0-smoke" and rdz.get("env") == "development"
      and [c.get("name") for c in ready_checks] == ["data_dir", "audit", "engine", "auth", "database", "llm", "stt"]
      and all(c.get("ok") is True and c.get("status") == "ok" for c in ready_checks[:3])
      and ready_auth.get("ok") is True and ready_auth.get("status") == "disabled"
      and "unauthenticated" in ready_auth.get("detail", "")
      and all(c.get("ok") is True and c.get("status") == "disabled" for c in ready_checks[4:])
      and "DATABASE_URL" in ready_checks[4].get("detail", "")
      and "OLLAMA_URL" in ready_checks[5].get("detail", "")
      and "STT_URL" in ready_checks[6].get("detail", ""),
      str(rdz)[:300])

# Postgres-backed accounts + assistant fail closed with 503 when DATABASE_URL is missing
acc_reg = load("res_account_register.json")
check("accounts.register_unavailable_503", status("res_account_register.json") == 503
      and "accounts unavailable" in acc_reg.get("error", "")
      and "DATABASE_URL not configured" in acc_reg.get("error", ""), str(acc_reg))
acc_login = load("res_account_login.json")
check("accounts.login_unavailable_503", status("res_account_login.json") == 503
      and "accounts unavailable" in acc_login.get("error", ""), str(acc_login))
acc_me = load("account_me.json")
check("accounts.me_unavailable_503", status("account_me.json") == 503
      and "accounts unavailable" in acc_me.get("error", ""), str(acc_me))
asst_convs = load("assistant_convs.json")
check("assistant.list_unavailable_503", status("assistant_convs.json") == 503
      and "assistant unavailable" in asst_convs.get("error", "")
      and "DATABASE_URL not configured" in asst_convs.get("error", ""), str(asst_convs))
asst_msg = load("res_assistant_msg.json")
check("assistant.message_unavailable_503", status("res_assistant_msg.json") == 503
      and "assistant unavailable" in asst_msg.get("error", ""), str(asst_msg))
asst_mem = load("assistant_memory.json")
check("assistant.memory_unavailable_503", status("assistant_memory.json") == 503
      and "assistant unavailable" in asst_mem.get("error", ""), str(asst_mem))
asst_fb = load("res_assistant_feedback.json")
check("assistant.feedback_unavailable_503", status("res_assistant_feedback.json") == 503
      and "assistant unavailable" in asst_fb.get("error", ""), str(asst_fb))
bars = load("bars.json")
sym = {s["symbol"]: s for s in bars["symbols"]}
check("bars.seeded", "SIMNIFTY" in sym and sym["SIMNIFTY"]["count"] == 250)

# run 1: stored symbol, auto schedule, 5% cap
r1 = load("res_run1.json"); rep1 = r1["report"]; ex1 = rep1["execution"]
check("run1.status_200", status("res_run1.json") == 200)
check("run1.version", rep1["version"] == "backtest-v2" and bool(rep1.get("engine_version")))
check("run1.fingerprint", r1["inputs_fingerprint"].startswith("sha256:") and len(r1["inputs_fingerprint"]) == 71)
cb1 = rep1["cost_breakdown"]
check("run1.breakdown_reconciles", close(sum(cb1.values()), rep1["total_costs"]))
check("run1.friction_reconciles", close(rep1["total_friction"], rep1["total_costs"] + rep1["slippage_cost"]))
check("run1.execution_auto", ex1["cost_schedule"] == "auto")
used1 = ex1["cost_schedules_used"]
order = ["nse-fno-2023-04", "nse-fno-2024-10", "nse-fno-2026-03", "nse-fno-2026-04"]
check("run1.auto_multi_schedule", len(used1) >= 2 and "nse-fno-2026-04" in used1 and used1 == sorted(used1, key=order.index), f"used={used1}")
check("run1.trades_fills_match", len(rep1["trades"]) > 0 and sum(t["fills"] for t in rep1["trades"]) == ex1["fills"])
check("run1.no_contract", rep1["contract"] is None)
check("run1.assumptions", len(rep1.get("assumptions", [])) >= 5)
check("run1.warnings_list", isinstance(rep1.get("warnings"), list))
check("run1.participation_5", ex1["max_participation_pct"] == 5 and ex1["slippage_bps"] == 1.0)

# run 2: tight cap → partial fills + warnings
r2 = load("res_run2.json"); rep2 = r2["report"]; ex2 = rep2["execution"]
check("run2.status_200", status("res_run2.json") == 200)
w2 = " | ".join(rep2.get("warnings", []))
check("run2.truncated_warning", "liquidity cap truncated" in w2, w2)
check("run2.more_fills", ex2["fills"] > ex1["fills"], f"{ex2['fills']} vs {ex1['fills']}")
check("run2.multi_fill_trade", any(t["fills"] > 2 for t in rep2["trades"]))
check("run2.brokerage_per_fill", close(rep2["cost_breakdown"]["brokerage"], 20.0 * ex2["fills"]), f"{rep2['cost_breakdown']['brokerage']} vs {20*ex2['fills']}")
check("run2.cap_assumption", any("capped at 0.01% of the bar's volume" in a for a in rep2["assumptions"]))
check("run2.fingerprint_differs", r2["inputs_fingerprint"] != r1["inputs_fingerprint"])

# run 3: pinned schedule + overrides
r3 = load("res_run3.json"); rep3 = r3["report"]; ex3 = rep3["execution"]
check("run3.status_200", status("res_run3.json") == 200)
check("run3.pinned", ex3["cost_schedule"] == "nse-fno-2024-10" and ex3["cost_schedules_used"] == ["nse-fno-2024-10"])
check("run3.overrides_echo", ex3["cost_overrides"] == {"brokerage_per_order": 0.0}, str(ex3["cost_overrides"]))
check("run3.zero_brokerage", rep3["cost_breakdown"]["brokerage"] == 0)
check("run3.cheaper_than_auto", rep3["total_costs"] < rep1["total_costs"], f"{rep3['total_costs']} vs {rep1['total_costs']}")
check("run3.assumptions", any("pinned to nse-fno-2024-10" in a for a in rep3["assumptions"]) and any("overrides" in a for a in rep3["assumptions"]))

# run 4: contract mode expiry settlement + lot change
r4 = load("res_run4.json"); rep4 = r4["report"]; ex4 = rep4["execution"]; c4 = rep4["contract"]
check("run4.status_200", status("res_run4.json") == 200)
t4 = rep4["trades"][0]
check("run4.units_from_lot_change", len(rep4["trades"]) == 1 and t4["qty"] == 120 and t4["fills"] == 2, str(t4))
check("run4.prices", close(t4["entry_price"], 100.5) and close(t4["exit_price"], 104.0))
check("run4.final_equity", close(rep4["final_equity"], 500000 + t4["net_pnl"]))
check("run4.contract_report", c4 is not None and c4["expiry_ts"] == 1777370400 and c4["lots"] == 2 and c4["lot_size"] == 50
      and c4["lot_changes"] == [{"from_ts": 1777228200, "lot_size": 60}] and c4["expired_in_position"] is True, str(c4))
w4 = " | ".join(rep4.get("warnings", []))
check("run4.expiry_warning", "settled at the contract expiry session close" in w4, w4)
check("run4.lot_change_warning", "lot-size revision(s) applied" in w4, w4)
check("run4.schedule", ex4["cost_schedules_used"] == ["nse-fno-2026-04"], str(ex4["cost_schedules_used"]))
check("run4.assumption", any("contract lifecycle" in a for a in rep4["assumptions"]))
check("run4.no_qty_required", rep4["trades"][0]["qty"] == 120)

# hand-check numbers from BACKTEST_SPECIFICATION.md §3.3
rh = load("res_hand.json"); reph = rh["report"]; th = reph["trades"][0]
check("hand.status_200", status("res_hand.json") == 200)
check("hand.entry_cost", close(th["entry_cost"], 24.050434, 1e-9), str(th["entry_cost"]))
check("hand.exit_cost", close(th["exit_cost"], 25.7124774, 1e-9), str(th["exit_cost"]))
check("hand.total_costs", close(reph["total_costs"], 49.7629114, 1e-9), str(reph["total_costs"]))
check("hand.net_pnl", close(th["net_pnl"], 50.2370886, 1e-9), str(th["net_pnl"]))
check("hand.final_equity", close(reph["final_equity"], 100050.2370886, 1e-9), str(reph["final_equity"]))
check("hand.fills", th["fills"] == 2 and reph["total_friction"] == reph["total_costs"])
check("hand.schedule", "nse-fno-2026-04" in reph["execution"]["cost_schedules_used"], str(reph["execution"]["cost_schedules_used"]))

# validation errors
def err(name, needle):
    f = name + ".json"
    ok = status(f) == 400
    got = load(f).get("error", "")
    check(name, ok and needle in got, f"status={status(f)} error={got!r}")

err("res_err_expiry", "bars extend beyond contract expiry")
err("res_err_strat_qty", "strategy.qty must be omitted when config.contract is set")
err("res_err_cfg_qty", "config.qty must be omitted when config.contract is set")
err("res_err_lot_order", "strictly increasing")
err("res_err_schedule", "config.cost_schedule: unknown")
err("res_err_participation", "config.max_participation_pct must be within (0, 100]")
err("res_err_override", "config.cost_overrides.gst must be within 0..=1")

# MCX non-agri futures: CRUDEOIL 100 bbl buy @6,000 / sell @6,100 (hand-check §MCX)
mf = load("res_mcx_fut.json"); repmf = mf["report"]; exmf = repmf["execution"]; tmf = repmf["trades"][0]
check("mcx_fut.status_200", status("res_mcx_fut.json") == 200)
check("mcx_fut.market", exmf["market"] == "mcx_non_agri" and exmf["cost_schedules_used"] == ["mcx-com-2026-04"], str(exmf.get("market")))
check("mcx_fut.trade", tmf["qty"] == 100 and close(tmf["entry_price"], 6000.0) and close(tmf["exit_price"], 6100.0), str(tmf))
check("mcx_fut.entry_cost", close(tmf["entry_cost"], 51.176, 1e-9), str(tmf["entry_cost"]))
check("mcx_fut.exit_cost", close(tmf["exit_cost"], 100.4356, 1e-9), str(tmf["exit_cost"]))
check("mcx_fut.total_costs", close(repmf["total_costs"], 151.6116, 1e-9), str(repmf["total_costs"]))
check("mcx_fut.ctt_sell_only", close(repmf["cost_breakdown"]["stt"], 61.0, 1e-9), str(repmf["cost_breakdown"]["stt"]))
check("mcx_fut.assumption", any("MCX commodity schedules (non-agri" in a for a in repmf["assumptions"]))

# MCX non-agri options: premium 50 × 100 → 80 × 100
mo = load("res_mcx_opt.json"); repmo = mo["report"]; exmo = repmo["execution"]; tmo = repmo["trades"][0]
check("mcx_opt.status_200", status("res_mcx_opt.json") == 200)
check("mcx_opt.market", exmo["segment"] == "options" and exmo["market"] == "mcx_non_agri", str(exmo.get("market")))
check("mcx_opt.entry_cost", close(tmo["entry_cost"], 26.2221, 1e-9), str(tmo["entry_cost"]))
check("mcx_opt.exit_cost", close(tmo["exit_cost"], 31.55536, 1e-9), str(tmo["exit_cost"]))
check("mcx_opt.total_costs", close(repmo["total_costs"], 57.77746, 1e-9), str(repmo["total_costs"]))
check("mcx_opt.ctt_premium", close(repmo["cost_breakdown"]["stt"], 4.0, 1e-9), str(repmo["cost_breakdown"]["stt"]))

# MCX agri futures: CTT exempt, SEBI ₹1/crore
ma = load("res_mcx_agri.json"); repma = ma["report"]; exma = repma["execution"]; tma = repma["trades"][0]
check("mcx_agri.status_200", status("res_mcx_agri.json") == 200)
check("mcx_agri.market", exma["market"] == "mcx_agri" and exma["cost_schedules_used"] == ["mcx-com-agri-2026-04"], str(exma.get("market")))
check("mcx_agri.entry_cost", close(tma["entry_cost"], 50.5388, 1e-9), str(tma["entry_cost"]))
check("mcx_agri.exit_cost", close(tma["exit_cost"], 38.78778, 1e-9), str(tma["exit_cost"]))
check("mcx_agri.total_costs", close(repma["total_costs"], 89.32658, 1e-9), str(repma["total_costs"]))
check("mcx_agri.stt_exempt", repma["cost_breakdown"]["stt"] == 0)
check("mcx_agri.assumption", any("agri: CTT exempt" in a for a in repma["assumptions"]))

# MCX contract mode: 23:30 IST expiry close accepts a 22:00 IST expiry-day bar
mc = load("res_mcx_contract.json"); repmc = mc["report"]; exmc = repmc["execution"]; tmc = repmc["trades"][0]; cmc = repmc["contract"]
check("mcx_contract.status_200", status("res_mcx_contract.json") == 200)
check("mcx_contract.expiry_close", cmc is not None and cmc["expiry_ts"] == 1777399200 and cmc["expired_in_position"] is True, str(cmc))
check("mcx_contract.trade", tmc["qty"] == 100 and close(tmc["entry_price"], 6000.0) and close(tmc["exit_price"], 6100.0), str(tmc))
check("mcx_contract.settlement_warning", "settled at the contract expiry session close" in " | ".join(repmc.get("warnings", [])))
check("mcx_contract.market", exmc["market"] == "mcx_non_agri")

# MCX validation errors
err("res_err_mcx_nse_sched", "applies to market equity_fno but config resolves to mcx_non_agri")
err("res_err_nse_mcx_sched", "applies to market mcx_non_agri but config resolves to equity_fno")
err("res_err_mcx_agri_sched", "applies to market mcx_non_agri but config resolves to mcx_agri")
err("res_err_mcx_class_on_nse", 'config.commodity_class: "agri" is only valid with config.exchange MCX')
err("res_err_mcx_exchange", 'config.exchange: unknown "NYSE" (want NSE, BSE or MCX)')
err("res_err_mcx_class_unknown", 'config.commodity_class: unknown class "energy" (want non_agri or agri)')
err("res_err_mcx_expiry_nse", "bars extend beyond contract expiry")

# MCX calendar
cmd = load("cal_mcx_day.json")
check("cal.mcx_non_agri_day", status("cal_mcx_day.json") == 200 and cmd.get("exchange") == "MCX" and cmd.get("category") == "non_agri"
      and cmd.get("is_session") is True and cmd.get("pre_open_ist") == "08:45" and cmd.get("open_ist") == "09:00"
      and cmd.get("close_ist") == "23:30", str(cmd))
cma = load("cal_mcx_agri_day.json")
check("cal.mcx_agri_day", status("cal_mcx_agri_day.json") == 200 and cma.get("category") == "agri"
      and cma.get("is_session") is True and cma.get("open_ist") == "09:00" and cma.get("close_ist") == "17:00", str(cma))
cms = load("cal_mcx_agri_sessions.json")
check("cal.mcx_agri_sessions", status("cal_mcx_agri_sessions.json") == 200 and cms.get("count") == 2
      and cms.get("category") == "agri" and [s["date"] for s in cms["sessions"]] == ["2026-04-27", "2026-04-28"]
      and all(s["close_ist"] == "17:00" for s in cms["sessions"]), str(cms)[:200])
check("cal.err_nse_category", status("cal_err_nse_cat.json") == 400 and "only valid with exchange=MCX" in load("cal_err_nse_cat.json").get("error", ""))
check("cal.err_exchange", status("cal_err_exchange.json") == 400 and "(want NSE, BSE or MCX)" in load("cal_err_exchange.json").get("error", ""))

# MCX instruments
imcx = load("inst_mcx.json")
check("inst.mcx_commodity_list", status("inst_mcx.json") == 200 and imcx.get("count") == 10
      and all(i["exchange"] == "MCX" and i["type"] == "commodity" for i in imcx["instruments"]), f"count={imcx.get('count')}")
gold = load("inst_gold.json").get("instrument", {})
check("inst.gold", status("inst_gold.json") == 200 and gold.get("symbol") == "GOLD" and gold.get("exchange") == "MCX"
      and gold.get("type") == "commodity" and gold.get("lot_size") == 100 and gold.get("tick_size") == 1
      and gold.get("builtin") is True, str(gold))

# dataset ingestion: dry run plans without writing, apply persists with provenance
idry = load("ing_dry.json")
check("ing.dry_status", status("ing_dry.json") == 200)
check("ing.dry_report", idry.get("dry_run") is True and not idry.get("receipt_id") and idry.get("session_close_ist") == "15:30"
      and idry.get("rows_accepted") == 3 and idry.get("inserted") == 3 and idry.get("updated") == 0
      and [s["symbol"] for s in idry["symbols"]] == ["RELIANCE", "TCS"], str(idry)[:300])
check("ing.dry_no_write", status("ing_rel_before.json") == 404)
audit_early = open(os.path.join(DATA, "audit.jsonl"), encoding="utf-8").read()
check("ing.dry_audit", '"action":"dataset_ingest_planned"' in audit_early
      and "source=nse-bhavcopy-fixture" in audit_early)

iapp = load("ing_apply.json")
check("ing.apply_status", status("ing_apply.json") == 200 and iapp.get("dry_run") is False and str(iapp.get("receipt_id", "")).startswith("ing-"))
check("ing.apply_counts", iapp.get("inserted") == 3 and iapp.get("updated") == 0 and iapp.get("unchanged") == 0
      and iapp.get("exchange") == "NSE" and iapp.get("rows_read") == 3, str(iapp)[:300])
irel = iapp["symbols"][0]
check("ing.apply_rel_meta", irel["symbol"] == "RELIANCE" and irel["rows"] == 2 and irel["inserted"] == 2
      and irel["first_ts"] == 1777284000 and irel["last_ts"] == 1777370400
      and irel["meta"]["source"] == "nse-bhavcopy-fixture" and irel["meta"]["dataset"] == "eod-cash"
      and irel["meta"]["licence"] == "smoke-fixture-only" and irel["meta"]["entitlement"] == "delayed-eod"
      and irel["meta"]["as_of"] == "2026-04-28T12:30:00Z" and len(irel["meta"]["fingerprint"]) == 64, str(irel)[:300])

irerun = load("ing_rerun.json")
check("ing.rerun_idempotent", status("ing_rerun.json") == 200 and irerun.get("inserted") == 0 and irerun.get("updated") == 0
      and irerun.get("unchanged") == 3 and irerun.get("receipt_id") != iapp.get("receipt_id"), str(irerun)[:300])

imcx = load("ing_mcx.json")
check("ing.mcx_agri", status("ing_mcx.json") == 200 and imcx.get("exchange") == "MCX" and imcx.get("commodity_class") == "agri"
      and imcx.get("session_close_ist") == "17:00" and imcx.get("inserted") == 1
      and [s["symbol"] for s in imcx["symbols"]] == ["CRUDEOIL"], str(imcx)[:300])

ibad = load("ing_bad.json")
check("ing.err_weekend", status("ing_bad.json") == 400 and "2026-04-26 is not a trading session (weekend)" in ibad.get("error", ""), str(ibad))

irelbar = load("ing_rel.json")
relbars = irelbar.get("bars", [])
check("ing.stored_nse", status("ing_rel.json") == 200 and irelbar.get("count") == 2
      and relbars[0]["ts"] == 1777284000 and close(relbars[0]["close"], 2890.5) and close(relbars[0]["volume"], 5000000, 1e-9)
      and relbars[1]["ts"] == 1777370400 and close(relbars[1]["close"], 2940.25)
      and irelbar["meta"]["source"] == "nse-bhavcopy-fixture" and irelbar["meta"]["entitlement"] == "delayed-eod", str(irelbar)[:300])
icrude = load("ing_crude.json")
crudebars = icrude.get("bars", [])
check("ing.stored_mcx", status("ing_crude.json") == 200 and icrude.get("count") == 1
      and crudebars[0]["ts"] == 1777375800 and close(crudebars[0]["close"], 6050) and close(crudebars[0]["volume"], 125000, 1e-9)
      and icrude["meta"]["source"] == "mcx-vendor-fixture" and icrude["meta"]["dataset"] == "eod-agri"
      and icrude["meta"]["as_of"] == "2026-04-27T18:30:00Z", str(icrude)[:300])

ilist = load("ing_list.json")
listed = {r["receipt_id"]: r for r in ilist.get("ingestions", [])}
check("ing.receipt_list", status("ing_list.json") == 200 and len(listed) == 3
      and iapp["receipt_id"] in listed and irerun["receipt_id"] in listed and imcx["receipt_id"] in listed
      and listed[imcx["receipt_id"]]["source"] == "mcx-vendor-fixture" and listed[imcx["receipt_id"]]["symbols"] == 1
      and listed[iapp["receipt_id"]]["inserted"] == 3, str(ilist)[:300])

irec = load("ing_receipt.json")
check("ing.receipt_get", status("ing_receipt.json") == 200 and irec.get("receipt_id") == iapp["receipt_id"] and irec.get("actor") == "api"
      and irec.get("manifest", {}).get("source") == "nse-bhavcopy-fixture"
      and irec.get("report", {}).get("inserted") == 3 and len(irec.get("report", {}).get("symbols", [])) == 2, str(irec)[:300])
audit_late = open(os.path.join(DATA, "audit.jsonl"), encoding="utf-8").read()
check("ing.audit", '"action":"dataset_ingested"' in audit_late
      and "source=mcx-vendor-fixture" in audit_late and iapp["receipt_id"] in audit_late)

# broker tradebook import + reconciliation against run 1
tbimp = load("tb_import.json")
check("tb.import_status", status("tb_import.json") == 200 and str(tbimp.get("import_id", "")).startswith("tb-"), str(tbimp)[:200])
check("tb.import_counts", tbimp.get("rows") == 4 and tbimp.get("accepted") == 3 and tbimp.get("duplicates") == 1
      and tbimp.get("symbols") == ["SIMNIFTY", "TCS"] and tbimp.get("source") == "smoke-broker"
      and tbimp.get("file_name") == "tradebook.csv", str(tbimp)[:300])
tblist = load("tb_list.json")
check("tb.list", status("tb_list.json") == 200 and any(i["import_id"] == tbimp["import_id"] for i in tblist.get("imports", []))
      and "fills" not in tblist.get("imports", [{}])[0], str(tblist)[:200])
tbget = load("tb_get.json")
check("tb.get", status("tb_get.json") == 200 and len(tbget.get("fills", [])) == 3
      and tbget["fills"][0]["symbol"] == "SIMNIFTY" and tbget["fills"][0]["side"] == "buy", str(tbget)[:200])
tb_run = load("run1_persisted.json"); tb_t0 = tb_run["report"]["trades"][0]
tbrep = load("res_reconcile.json")
tb_exp_gross = sum(t["gross_pnl"] for t in tb_run["report"]["trades"])
tb_act_gross = ((tb_t0["exit_price"] - 0.25) - (tb_t0["entry_price"] + 1)) * tb_t0["qty"]
check("tb.reconcile_status", status("res_reconcile.json") == 200 and tbrep.get("version") == "reconcile-v2"
      and tbrep.get("symbol") == "SIMNIFTY" and tbrep.get("matched") == 1
      and tbrep.get("expected_trades") == len(tb_run["report"]["trades"])
      and tbrep.get("actual_trades") == 1 and tbrep.get("actual_fills") == 2
      and tbrep.get("other_symbol_fills") == 1 and tbrep.get("other_symbols") == ["TCS"]
      and tbrep.get("open_qty") == 0 and len(tbrep.get("assumptions", [])) >= 9, str(tbrep)[:400])
tbp0 = tbrep["pairs"][0]
check("tb.reconcile_pair", close(tbp0["entry_diff"], 1.0) and close(tbp0["exit_diff"], -0.25)
      and close(tbp0["entry_diff_bps"], 10000.0 / tb_t0["entry_price"])
      and close(tbp0["exit_diff_bps"], -2500.0 / tb_t0["exit_price"])
      and close(tbp0["gross_diff"], -1.25 * tb_t0["qty"]) and tbp0["entry_ts_diff"] == 0, str(tbp0)[:300])
check("tb.reconcile_totals", close(tbrep["total_expected_gross"], tb_exp_gross)
      and close(tbrep["total_actual_gross"], tb_act_gross)
      and close(tbrep["total_gross_diff"], tb_act_gross - tb_exp_gross)
      and tbrep.get("unmatched_expected") == len(tb_run["report"]["trades"]) - 1
      and tbrep.get("unmatched_actual") == 0, str(tbrep)[:300])
check("tb.reconcile_no_charges", tbrep.get("charges_included") is False
      and tbrep.get("fills_with_charges") == 0 and close(tbrep.get("actual_fill_charges", -1), 0)
      and close(tbrep.get("total_expected_costs", -1), sum(t["costs"] for t in tb_run["report"]["trades"]))
      and close(tbrep.get("total_actual_charges", -1), 0)
      and close(tbrep.get("total_actual_net", 999), tb_act_gross)
      and "actual_charge_breakdown" not in tbrep
      and any("no charges on" in w for w in tbrep.get("warnings", [])), str(tbrep)[:400])
audit_tb = open(os.path.join(DATA, "audit.jsonl"), encoding="utf-8").read()
check("tb.audit", '"action":"tradebook_imported"' in audit_tb and tbimp["import_id"] in audit_tb
      and '"action":"fills_reconciled"' in audit_tb and tb_run["id"] in audit_tb)

# broker tradebook import carrying charges + net P&L reconciliation
tb2 = load("tb_import_charges.json")
check("tb2.import_charges", status("tb_import_charges.json") == 200
      and tb2.get("charges_included") is True and close(tb2.get("total_charges", -1), 24.72)
      and tb2.get("rows") == 4 and tb2.get("accepted") == 3 and tb2.get("duplicates") == 1
      and len(tb2.get("fills", [])) == 3
      and close(tb2["fills"][0].get("charges", {}).get("total", -1), 9.36)
      and close(tb2["fills"][0].get("charges", {}).get("brokerage", -1), 5)
      and tb2["fills"][2].get("charges") is None, str(tb2)[:400])
tb2get = load("tb_get_charges.json")
check("tb2.get_charges", status("tb_get_charges.json") == 200 and tb2get.get("charges_included") is True
      and close(tb2get.get("total_charges", -1), 24.72)
      and close(tb2get["fills"][1].get("charges", {}).get("stt", -1), 7)
      and close(tb2get["fills"][1].get("charges", {}).get("total", -1), 15.36), str(tb2get)[:300])
tb2rep = load("res_reconcile_charges.json")
tb_cb = tb_run["report"]["cost_breakdown"]
tb_costs = sum(t["costs"] for t in tb_run["report"]["trades"])
tb_exp_net = sum(t["net_pnl"] for t in tb_run["report"]["trades"])
tb2_act_net = tb_act_gross - 24.72
check("tb2.reconcile_status", status("res_reconcile_charges.json") == 200 and tb2rep.get("version") == "reconcile-v2"
      and tb2rep.get("charges_included") is True and tb2rep.get("fills_with_charges") == 2
      and close(tb2rep.get("actual_fill_charges", -1), 24.72)
      and close(tb2rep.get("total_actual_charges", -1), 24.72)
      and close(tb2rep.get("total_expected_costs", -1), tb_costs)
      and close(tb2rep.get("total_charges_diff", 999), 24.72 - tb_costs)
      and close(tb2rep.get("total_expected_net", 999), tb_exp_net)
      and close(tb2rep.get("total_actual_net", 999), tb2_act_net)
      and close(tb2rep.get("total_net_diff", 999), tb2_act_net - tb_exp_net)
      and tb2rep.get("matched") == 1, str(tb2rep)[:400])
tb2p0 = tb2rep["pairs"][0]
check("tb2.reconcile_pair_net", close(tb2p0.get("actual_charges", -1), 24.72)
      and close(tb2p0.get("actual_net_pnl", 999), tb_act_gross - 24.72)
      and close(tb2p0.get("costs_diff", 999), 24.72 - tb_t0["costs"])
      and close(tb2p0.get("net_diff", 999), (tb_act_gross - 24.72) - tb_t0["net_pnl"])
      and close(tb2p0["actual"].get("charges", -1), 24.72)
      and close(tb2rep.get("matched_actual_charges", -1), 24.72)
      and close(tb2rep.get("matched_costs_diff", 999), 24.72 - tb_t0["costs"])
      and close(tb2rep.get("matched_net_diff", 999), (tb_act_gross - 24.72) - tb_t0["net_pnl"]), str(tb2p0)[:300])
tb2ab = tb2rep.get("actual_charge_breakdown", {})
tb2rb = tb2rep.get("run_cost_breakdown", {})
check("tb2.reconcile_breakdown", close(tb2ab.get("brokerage", -1), 10) and close(tb2ab.get("stt", -1), 7)
      and close(tb2ab.get("exchange_txn", -1), 4) and close(tb2ab.get("stamp_duty", -1), 1)
      and close(tb2ab.get("sebi_fee", -1), 0.2) and close(tb2ab.get("gst", -1), 2.52)
      and close(tb2ab.get("total", -1), 24.72)
      and all(close(tb2rb.get(k, -1), tb_cb[k]) for k in ("brokerage", "stt", "exchange_txn", "stamp_duty", "sebi_fee", "gst")), str(tb2ab)[:300])
check("tb2.reconcile_warnings", not any("no charges on" in w for w in tb2rep.get("warnings", []))
      and not any("have no charges" in w for w in tb2rep.get("warnings", [])), str(tb2rep.get("warnings"))[:300])
audit_tb2 = open(os.path.join(DATA, "audit.jsonl"), encoding="utf-8").read()
check("tb2.audit", '"action":"fills_reconciled"' in audit_tb2 and "charges=true" in audit_tb2)

# evidence-linked execution reviews (frozen evidence + editable notes)
from datetime import datetime
def parse_ts(s):
    return datetime.fromisoformat(str(s).replace("Z", "+00:00"))

rv = load("res_review.json").get("review", {})
rv_ev = rv.get("evidence", {})
rv_run = rv_ev.get("run", {})
rv_imp = rv_ev.get("import", {})
rv_rep = rv_ev.get("reconcile", {})
rv_digest = rv_ev.get("reconcile_digest", "")
check("rv.create", status("res_review.json") == 201 and str(rv.get("id", "")).startswith("rv-")
      and rv.get("revision") == 1 and rv.get("actor") == "api"
      and rv.get("run_id") == tb_run["id"] and rv.get("import_id") == tb2["import_id"]
      and rv.get("symbol") == "SIMNIFTY" and rv.get("title") == "SIMNIFTY charges review"
      and rv.get("hypothesis") == "Charges stay near the modelled schedule"
      and "lesson" not in rv and rv.get("tags") == ["charges", "smoke"], str(rv)[:400])
check("rv.evidence_provenance", rv_ev.get("symbol") == "SIMNIFTY"
      and rv_run.get("strategy") == "ema_cross"
      and rv_run.get("inputs_fingerprint") == tb_run.get("inputs_fingerprint")
      and rv_run.get("created_at") == tb_run.get("created_at")
      and rv_imp.get("source") == "smoke-broker" and rv_imp.get("file_name") == "tradebook_charges.csv"
      and rv_imp.get("rows") == 4 and rv_imp.get("accepted") == 3 and rv_imp.get("duplicates") == 1
      and rv_imp.get("charges_included") is True and close(rv_imp.get("total_charges", -1), 24.72)
      and rv_imp.get("imported_at") == tb2.get("imported_at"), str(rv_ev)[:400])
check("rv.evidence_reconcile", rv_rep.get("version") == "reconcile-v2" and rv_rep.get("run_id") == tb_run["id"]
      and rv_rep.get("import_id") == tb2["import_id"] and rv_rep.get("matched") == 1
      and rv_rep.get("charges_included") is True
      and close(rv_rep.get("actual_fill_charges", -1), 24.72)
      and close(rv_rep.get("total_net_diff", 999), tb2_act_net - tb_exp_net)
      and close(rv_rep.get("total_charges_diff", 999), 24.72 - tb_costs)
      and close(rv_rep.get("pairs", [{}])[0].get("actual_charges", -1), 24.72)
      and len(rv_digest) == 64 and all(c in "0123456789abcdef" for c in rv_digest), str(rv_rep)[:400])
rv_list = load("rv_list.json")
check("rv.list", status("rv_list.json") == 200
      and any(s.get("id") == rv["id"] and s.get("has_lesson") is False
              and s.get("matched") == 1 and s.get("charges_included") is True
              and close(s.get("total_net_diff", 999), tb2_act_net - tb_exp_net)
              and "evidence" not in s for s in rv_list.get("reviews", [])), str(rv_list)[:300])
rv_get = load("rv_get.json").get("review", {})
check("rv.get", status("rv_get.json") == 200 and rv_get.get("id") == rv["id"]
      and rv_get.get("evidence", {}).get("reconcile_digest") == rv_digest
      and rv_get.get("evidence", {}).get("reconcile") == rv_rep, str(rv_get)[:300])
rv_upd = load("res_review_update.json").get("review", {})
check("rv.update_notes", status("res_review_update.json") == 200 and rv_upd.get("revision") == 2
      and rv_upd.get("title") == "SIMNIFTY charges review (edited)"
      and rv_upd.get("lesson") == "Slippage and statutory charges both hit net P&L"
      and rv_upd.get("tags") == ["charges", "net"]
      and rv_upd.get("evidence") == rv.get("evidence")
      and rv_upd.get("created_at") == rv.get("created_at")
      and parse_ts(rv_upd.get("updated_at")) >= parse_ts(rv.get("updated_at")), str(rv_upd)[:300])
rv_bad = load("res_review_bad.json")
check("rv.update_rejects_immutable", status("res_review_bad.json") == 400
      and "unknown field" in rv_bad.get("error", ""), str(rv_bad)[:200])
check("rv.errors", status("res_review_missing_run.json") == 404
      and status("res_review_missing_import.json") == 404
      and status("rv_missing.json") == 404,
      f"{status('res_review_missing_run.json')}/{status('res_review_missing_import.json')}/{status('rv_missing.json')}")
rv_del = load("res_review_delete.json")
check("rv.delete", status("res_review_delete.json") == 200 and rv_del.get("deleted") == rv["id"]
      and status("rv_after_delete.json") == 404, str(rv_del)[:200])
audit_rv = open(os.path.join(DATA, "audit.jsonl"), encoding="utf-8").read()
check("rv.audit", '"action":"review_created"' in audit_rv and rv["id"] in audit_rv
      and '"action":"review_updated"' in audit_rv and "revision=2" in audit_rv
      and '"action":"review_deleted"' in audit_rv, "")

# watchlists (named research symbol lists)
wl = load("res_watchlist.json").get("watchlist", {})
check("wl.create", status("res_watchlist.json") == 201 and str(wl.get("id", "")).startswith("wl-")
      and wl.get("name") == "F&O Focus" and wl.get("description") == "liquid index + single stock"
      and wl.get("symbols") == ["SIMNIFTY", "NIFTY"] and wl.get("revision") == 1
      and wl.get("actor") == "api", str(wl)[:300])
wl_list = load("wl_list.json")
check("wl.list", status("wl_list.json") == 200 and wl_list.get("count") == 1
      and len(wl_list.get("watchlists", [])) == 1
      and wl_list["watchlists"][0].get("id") == wl.get("id"), str(wl_list)[:300])
wl_get = load("wl_get.json").get("watchlist", {})
check("wl.get", status("wl_get.json") == 200 and wl_get.get("id") == wl.get("id")
      and wl_get.get("symbols") == ["SIMNIFTY", "NIFTY"], str(wl_get)[:300])
wl_upd = load("res_watchlist_update.json").get("watchlist", {})
check("wl.update", status("res_watchlist_update.json") == 200 and wl_upd.get("revision") == 2
      and wl_upd.get("name") == "F&O Core" and wl_upd.get("description") == "edited"
      and wl_upd.get("symbols") == ["SIMNIFTY", "BANKNIFTY"]
      and wl_upd.get("created_at") == wl.get("created_at")
      and parse_ts(wl_upd.get("updated_at")) >= parse_ts(wl.get("updated_at")), str(wl_upd)[:300])
wl_bad = load("res_watchlist_bad_symbol.json")
check("wl.invalid_symbol_400", status("res_watchlist_bad_symbol.json") == 400
      and "invalid symbol" in wl_bad.get("error", ""), str(wl_bad)[:200])
wl_spoof = load("res_watchlist_spoof.json")
check("wl.rejects_server_fields", status("res_watchlist_spoof.json") == 400
      and "unknown field" in wl_spoof.get("error", ""), str(wl_spoof)[:200])
wl_tmp = load("res_watchlist_tmp.json").get("watchlist", {})
wl_del = load("res_watchlist_delete.json")
check("wl.delete", status("res_watchlist_tmp.json") == 201 and wl_tmp.get("symbols") == ["TATAMOTORS"]
      and status("res_watchlist_delete.json") == 200 and wl_del.get("deleted") == wl_tmp.get("id")
      and status("wl_after_delete.json") == 404, str(wl_del)[:200])
audit_wl = open(os.path.join(DATA, "audit.jsonl"), encoding="utf-8").read()
check("wl.audit", '"action":"watchlist_created"' in audit_wl and wl["id"] in audit_wl
      and '"action":"watchlist_updated"' in audit_wl and "revision=2" in audit_wl
      and '"action":"watchlist_deleted"' in audit_wl, "")

# regime attribution for run 1
att = load("run1_attribution.json")
att_tr = tb_run["report"]["trades"]
att_wins = sum(1 for t in att_tr if t["net_pnl"] > 0)
att_losses = sum(1 for t in att_tr if t["net_pnl"] < 0)
att_be = len(att_tr) - att_wins - att_losses
check("attr.status", status("run1_attribution.json") == 200 and att.get("version") == "attribution-v1"
      and att.get("run_id") == tb_run["id"] and att.get("symbol") == "SIMNIFTY"
      and att.get("strategy") == "ema_cross" and att.get("regime_version") == "regime-v1"
      and att.get("inputs_fingerprint") == tb_run.get("inputs_fingerprint"), str(att)[:300])
check("attr.trades", att.get("trades") == len(att_tr) and att.get("attributed") == len(att_tr)
      and att.get("wins") == att_wins and att.get("losses") == att_losses and att.get("breakeven") == att_be
      and close(att.get("win_rate", -1), att_wins / len(att_tr))
      and close(att.get("net_pnl", 0), sum(t["net_pnl"] for t in att_tr), 1e-3)
      and close(att.get("costs", 0), sum(t["costs"] for t in att_tr), 1e-3), str(att)[:300])
att_rows = att.get("trade_attribution", [])
check("attr.strictly_before_entry", len(att_rows) == len(att_tr)
      and all(r.get("attributed") is True and 0 < r.get("regime_ts", 0) < r.get("entry_ts", 0)
              and r.get("trend") and r.get("volatility") and r.get("participation") and r.get("event") for r in att_rows),
      str(att_rows[:1])[:250])
cs = att.get("current_states", {})
check("attr.current_states", all(isinstance(cs.get(k), str) and cs.get(k) for k in ("trend", "volatility", "participation", "event"))
      and att.get("regime_as_of_ts", 0) > 0 and att.get("bars") == tb_run.get("bars"), str(cs)[:200])
dims = att.get("dimensions", [])
dim_names = [d["name"] for d in dims]
def att_dim_ok(d):
    bs = d["buckets"]
    states = [b["state"] for b in bs]
    return (states == sorted(states)
            and sum(b["trades"] for b in bs) == att["attributed"]
            and close(sum(b["share"] for b in bs), 1.0, 1e-9)
            and all((b["trades"] < 10) == (b["sample_tier"] == "insufficient") for b in bs)
            and all((10 <= b["trades"] < 30) == (b["sample_tier"] == "small") for b in bs)
            and all((b["trades"] >= 30) == (b["sample_tier"] == "adequate") for b in bs)
            and all(b.get("win_rate_ci", {}).get("method") == "wilson" for b in bs))
check("attr.dimensions", dim_names == ["trend", "volatility", "participation", "event"] and all(att_dim_ok(d) for d in dims),
      str(dim_names)[:200])
att_th = att.get("thresholds", {})
check("attr.thresholds", att_th.get("insufficient_below") == 10 and att_th.get("small_below") == 30
      and att_th.get("confidence_level") == 0.95, str(att_th))
att_ci = att.get("win_rate_ci") or {}
att_nci = att.get("net_pnl_ci") or {}
check("attr.intervals", att_ci.get("method") == "wilson" and att_ci.get("confidence") == 0.95
      and 0 <= att_ci.get("low", -1) <= att_ci.get("high", 2) <= 1
      and att_nci.get("method") == "normal" and att_nci.get("low", 1) <= att_nci.get("high", -1), str(att_ci)[:200])
has_insuff = any(b["sample_tier"] == "insufficient" for d in dims for b in d["buckets"])
warn_insuff = any("insufficient sample" in w for w in att.get("warnings", []))
check("attr.sample_warnings", (not has_insuff) or warn_insuff, str(att.get("warnings"))[:250])
att_ds = att.get("dataset") or {}
check("attr.provenance", len(att.get("assumptions", [])) >= 5 and len(att.get("limitations", [])) >= 4
      and isinstance(att.get("warnings"), list) and att_ds.get("symbol") == "SIMNIFTY", str(att_ds)[:200])
check("attr.missing_run_404", status("attr_missing.json") == 404)
audit_att = open(os.path.join(DATA, "audit.jsonl"), encoding="utf-8").read()
check("attr.audit", '"action":"attribution_evaluated"' in audit_att and tb_run["id"] in audit_att
      and "regime=regime-v1" in audit_att and "version=attribution-v1" in audit_att)

# walk-forward
wfr = load("res_wf.json")
check("wf.status_200", status("res_wf.json") == 200)
wrep = wfr["report"]
check("wf.version_v2", wrep["version"] == "walkforward-v2" and len(wrep["windows"]) >= 1 and wrep["candidates_per_window"] == 4)
check("wf.oos_metrics", isinstance(wrep["oos"].get("total_costs"), (int, float)) and wrep["oos"]["final_equity"] > 0)
err("res_err_wf_contract", "config.contract is not supported in walk-forward")

# persisted run + exports
persisted = load("run1_persisted.json")
check("persisted.fingerprint", persisted["inputs_fingerprint"] == r1["inputs_fingerprint"])
check("persisted.execution", persisted["report"]["execution"]["cost_schedule"] == "auto")
p4 = load("run4_persisted.json")
pc = p4["config"]["contract"]
check("persisted.contract_normalized",
      "expiry" not in pc and pc["expiry_ts"] == 1777370400 and pc["lot_changes"] == [{"from_ts": 1777228200, "lot_size": 60}]
      and p4["report"]["contract"]["expired_in_position"] is True, str(pc))
csv_status = status("run1_trades.csv")
csv = open(os.path.join(DATA, "run1_trades.csv"), encoding="utf-8").read().strip().splitlines()
check("export.csv", csv_status == 200 and csv[0].startswith("trade_no,entry_ts,entry_time_ist,entry_price") and len(csv) == len(rep1["trades"]) + 1, f"status={csv_status} lines={len(csv)}")
exported = load("run1_export.json")
check("export.json", status("run1_export.json") == 200 and exported["report"]["version"] == "backtest-v2")

# audit trail
audit = open(os.path.join(DATA, "audit.jsonl"), encoding="utf-8").read()
check("audit.backtest_run", "backtest_run" in audit and "version=backtest-v2" in audit)

# backup / verify / restore of local persistence + audit log
bk_create = load("backup/create.json")
bk_verify = load("backup/verify.json")
bk_restore = load("backup/restore.json")
bk_files = bk_create.get("files", [])
bk_paths = [f.get("path", "") for f in bk_files]
check("backup.create_manifest", bk_create.get("format_version") == 1
      and bk_create.get("app_version") == "0.1.0-smoke" and bool(bk_create.get("created_at"))
      and bk_create.get("file_count") == len(bk_files) and len(bk_files) >= 3
      and bk_create.get("total_bytes") == sum(f.get("size", -1) for f in bk_files)
      and bk_paths == sorted(bk_paths) and "audit.jsonl" in bk_paths
      and any(p.startswith("data/bars/") for p in bk_paths)
      and any(p.startswith("data/tradebooks/") for p in bk_paths)
      and all(len(f.get("sha256", "")) == 64 and f["sha256"] == f["sha256"].lower() for f in bk_files),
      str(bk_create)[:300])
check("backup.verify_matches_create", bk_verify == bk_create, str(bk_verify)[:200])
check("backup.restore_matches_create", bk_restore == bk_create, str(bk_restore)[:200])
restored_root = os.path.join(DATA, "backup", "restored")
restored_count = sum(len(fs) for _, _, fs in os.walk(restored_root))
check("backup.restored_tree_count", restored_count == bk_create.get("file_count"),
      f"{restored_count} vs {bk_create.get('file_count')}")
tamper_err = open(os.path.join(DATA, "backup", "tamper_verify.err"), encoding="utf-8").read()
check("backup.tampered_rejected", status("backup/tamper_verify") != 0 and "checksum mismatch" in tamper_err,
      tamper_err[:200])
tamper_restore_err = open(os.path.join(DATA, "backup", "tamper_restore.err"), encoding="utf-8").read()
check("backup.tampered_restore_rejected", status("backup/tamper_restore") != 0
      and "checksum mismatch" in tamper_restore_err
      and not os.path.exists(os.path.join(DATA, "backup", "tampered_restore")),
      tamper_restore_err[:200])
existing_err = open(os.path.join(DATA, "backup", "existing_restore.err"), encoding="utf-8").read()
check("backup.restore_refuses_existing_dest", status("backup/existing_restore") != 0
      and "already exists" in existing_err, existing_err[:200])
overwrite_err = open(os.path.join(DATA, "backup", "overwrite.err"), encoding="utf-8").read()
check("backup.create_refuses_overwrite", status("backup/overwrite") != 0
      and "already exists" in overwrite_err, overwrite_err[:200])
check("backup.no_staging_leftovers",
      not any(n.startswith(".mp-restore-") for n in os.listdir(os.path.join(DATA, "backup"))), "")

# API-key authentication: public probes, scoped access, actor attribution, startup failures
def text(name):
    with open(os.path.join(DATA, name), encoding="utf-8", errors="replace") as f:
        return f.read()

check("auth.health_public", status("authdata/auth_health.json") == 200 and load("authdata/auth_health.json").get("status") == "ok")
auth_rdz = load("authdata/auth_readyz.json")
auth_checks = auth_rdz.get("checks", [])
auth_rdz_auth = next((c for c in auth_checks if c.get("name") == "auth"), {})
check("auth.readyz_public", status("authdata/auth_readyz.json") == 200 and auth_rdz.get("status") == "ready"
      and [c.get("name") for c in auth_checks] == ["data_dir", "audit", "engine", "auth", "database", "llm", "stt"]
      and all(c.get("ok") is True for c in auth_checks)
      and all(c.get("status") == "ok" for c in auth_checks[:4])
      and all(c.get("status") == "disabled" for c in auth_checks[4:])
      and auth_rdz_auth.get("detail") == "API key required", str(auth_rdz)[:300])
missing = load("authdata/meta_missing.json")
check("auth.missing_key_401", status("authdata/meta_missing.json") == 401
      and missing.get("error") == "missing API key"
      and 'www-authenticate: bearer realm="marketpulse"' in text("authdata/meta_missing.json.headers").lower(),
      text("authdata/meta_missing.json.headers")[:200])
bad = load("authdata/meta_bad.json")
check("auth.bad_key_401", status("authdata/meta_bad.json") == 401 and bad.get("error") == "invalid API key"
      and 'www-authenticate: bearer realm="marketpulse"' in text("authdata/meta_bad.json.headers").lower(),
      str(bad))
reader_meta = load("authdata/meta_reader.json")
check("auth.reader_meta", status("authdata/meta_reader.json") == 200 and reader_meta.get("auth_enabled") is True
      and reader_meta.get("actor") == "reader" and reader_meta.get("scope") == "read", str(reader_meta))
writer_meta = load("authdata/meta_writer.json")
check("auth.writer_meta", status("authdata/meta_writer.json") == 200
      and writer_meta.get("actor") == "trader" and writer_meta.get("scope") == "write", str(writer_meta))
ro_err = load("authdata/journal_reader.json")
check("auth.read_only_403", status("authdata/journal_reader.json") == 403
      and "API key is read-only" in ro_err.get("error", ""), str(ro_err))
check("auth.meta_account_flags", reader_meta.get("accounts_enabled") is False
      and reader_meta.get("assistant_enabled") is False
      and reader_meta.get("stt_enabled") is False, str(reader_meta))
auth_reg = load("authdata/account_register.json")
check("auth.public_register_unavailable_503", status("authdata/account_register.json") == 503
      and "accounts unavailable" in auth_reg.get("error", "")
      and "DATABASE_URL" in auth_reg.get("error", ""), str(auth_reg))
auth_login = load("authdata/account_login.json")
check("auth.public_login_unavailable_503", status("authdata/account_login.json") == 503
      and "accounts unavailable" in auth_login.get("error", ""), str(auth_login))
jw = load("authdata/journal_writer.json")
check("auth.writer_journal_201", status("authdata/journal_writer.json") == 201
      and isinstance(jw.get("entry"), dict) and jw["entry"].get("symbol") == "NIFTY", str(jw)[:200])
tb_auth = load("authdata/tb_import.json")
check("auth.writer_tradebook_actor", status("authdata/tb_import.json") == 200
      and tb_auth.get("actor") == "trader" and str(tb_auth.get("import_id", "")).startswith("tb-"), str(tb_auth)[:200])
tb_list_auth = load("authdata/tb_list.json")
check("auth.reader_tradebook_list", status("authdata/tb_list.json") == 200
      and any(i.get("import_id") == tb_auth.get("import_id") and i.get("actor") == "trader"
              for i in tb_list_auth.get("imports", [])), str(tb_list_auth)[:200])
auth_audit = text("authdata/audit.jsonl")
check("auth.audit_actor_journal", '"action":"journal_entry_created"' in auth_audit and '"actor":"trader"' in auth_audit,
      auth_audit[-300:])
check("auth.audit_actor_tradebook", '"action":"tradebook_imported"' in auth_audit and '"actor":"trader"' in auth_audit,
      auth_audit[-300:])
combined_auth = auth_audit + text("authdata/api.log") + text("authdata/meta_reader.json") + text("authdata/journal_writer.json")
check("auth.no_secret_leak",
      "read-secret-0123456789" not in combined_auth and "write-secret-0123456789" not in combined_auth, "")
check("auth.prod_requires_keys", status("authdata/fail_prod.out") not in (0, 124)
      and "API_KEYS is required" in text("authdata/fail_prod.out"), text("authdata/fail_prod.out")[:300])
bad_keys_out = text("authdata/fail_bad.out")
check("auth.malformed_keys_fail_closed", status("authdata/fail_bad.out") not in (0, 124)
      and "secret must be at least" in bad_keys_out and "reader:read:short" not in bad_keys_out, bad_keys_out[:300])

print(f"\n{passes} passed, {len(fails)} failed")
if fails:
    print("failed:", ", ".join(fails))
    sys.exit(1)
PY
