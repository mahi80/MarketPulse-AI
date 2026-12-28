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
rm -rf "$DATA"
mkdir -p "$DATA"

cd "$ROOT/services/engine-rs"
cargo build --quiet
cd "$ROOT/services/api-go"
go build -o "$DATA/mp-api" ./cmd/api
ENGINE="$ROOT/services/engine-rs/target/debug/mp-engine"

go run ./cmd/seed-demo -data "$DATA" -sessions 250 -end 2026-12-24 > "$DATA/seed.json"

ENGINE_BIN="$ENGINE" PORT="$PORT" DATA_DIR="$DATA" AUDIT_FILE="$DATA/audit.jsonl" \
  APP_VERSION=0.1.0-smoke "$DATA/mp-api" > "$DATA/api.log" 2>&1 &
API_PID=$!
trap 'kill $API_PID 2>/dev/null || true' EXIT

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
get /api/v1/bars bars.json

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

# 6) fetch the persisted runs 1 and 4 and the CSV/JSON exports of run 1
RUN1=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["run_id"])' "$DATA/res_run1.json")
RUN4=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["run_id"])' "$DATA/res_run4.json")
get "/api/v1/backtests/$RUN1" run1_persisted.json
get "/api/v1/backtests/$RUN4" run4_persisted.json
get "/api/v1/backtests/$RUN1/export?format=csv" run1_trades.csv
get "/api/v1/backtests/$RUN1/export?format=json" run1_export.json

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
check("meta.backtest_enabled", status("meta.json") == 200 and load("meta.json").get("backtest_enabled") is True)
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

print(f"\n{passes} passed, {len(fails)} failed")
if fails:
    print("failed:", ", ".join(fails))
    sys.exit(1)
PY
