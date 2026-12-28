#!/usr/bin/env python3
"""Generate independent golden vectors for the MarketPulse Rust engine.

This script is a standalone Python re-implementation of the published
conventions (calendar rules, Indian derivatives charge schedule, Black-Scholes-
Merton closed forms, option expiry payoff and the documented backtest execution
semantics). It does not import or invoke `mp-engine`; the generated JSON is
checked in and `tests/engine_golden.rs` asserts the Rust engine matches it.

Usage: python3 tests/golden/gen_engine_golden.py
"""
import json
import math
import os
from datetime import date, datetime, timedelta, timezone
from pathlib import Path

IST = timezone(timedelta(hours=5, minutes=30))


def ts_ist(y, m, d, hh=0, mm=0, ss=0):
    return int(datetime(y, m, d, hh, mm, ss, tzinfo=IST).timestamp())


# ---------------------------------------------------------------------------
# Calendar rules
# ---------------------------------------------------------------------------
HOLIDAYS = ["2026-12-29", "2027-01-26", "2027-03-10"]
HOLIDAY_SET = {date.fromisoformat(x) for x in HOLIDAYS}


def is_trading_day(d):
    return d.weekday() < 5 and d not in HOLIDAY_SET


def weekly_expiry_for_week(exchange, d):
    target = 1 if exchange == "nse" else 3  # Tue / Thu (Monday == 0)
    week_start = d - timedelta(days=d.weekday())
    cand = week_start + timedelta(days=target)
    while not is_trading_day(cand):
        cand -= timedelta(days=1)
    return cand


def is_weekly_expiry(exchange, d):
    return is_trading_day(d) and weekly_expiry_for_week(exchange, d) == d


def is_monthly_expiry(exchange, d):
    if not is_weekly_expiry(exchange, d):
        return False
    return weekly_expiry_for_week(exchange, d + timedelta(days=7)).month != d.month


def calendar_vectors():
    dates = [
        "2026-12-27", "2026-12-28", "2026-12-29", "2026-12-30", "2026-12-31",
        "2027-01-05", "2027-01-25", "2027-01-26", "2027-01-27", "2027-01-28",
        "2027-02-02", "2027-03-09", "2027-03-10",
    ]
    cases = []
    for ds in dates:
        d = date.fromisoformat(ds)
        for exch in ("nse", "bse"):
            cases.append({
                "exchange": exch,
                "date": ds,
                "is_trading_day": is_trading_day(d),
                "weekly_expiry": weekly_expiry_for_week(exch, d).isoformat(),
                "is_weekly_expiry": is_weekly_expiry(exch, d),
                "is_monthly_expiry": is_monthly_expiry(exch, d),
            })

    session_cases = []
    def add_session(y, mo, d, hh, mm, window=10):
        dt = datetime(y, mo, d, hh, mm, tzinfo=IST)
        t = dt.time()
        trading = is_trading_day(dt.date())
        open_t = dt.replace(hour=9, minute=15, second=0, microsecond=0)
        close_t = dt.replace(hour=15, minute=30, second=0, microsecond=0)
        session_cases.append({
            "datetime": dt.strftime("%Y-%m-%d %H:%M"),
            "market_open": trading and t >= dt.replace(hour=9, minute=15).time() and t < dt.replace(hour=15, minute=30).time(),
            "pre_open": trading and t >= dt.replace(hour=9, minute=0).time() and t < dt.replace(hour=9, minute=15).time(),
            "minutes_since_open": int((dt - open_t).total_seconds() // 60),
            "near_close_window": window,
            "near_close": 0 <= int((close_t - dt).total_seconds() // 60) <= window,
        })

    for hm in ((9, 0), (9, 5), (9, 14), (9, 15), (10, 15), (15, 20), (15, 25), (15, 29), (15, 30)):
        add_session(2026, 12, 28, hm[0], hm[1])
    add_session(2026, 12, 27, 11, 0)  # Sunday
    add_session(2026, 12, 29, 11, 0)  # holiday
    return {"holidays": HOLIDAYS, "cases": cases, "session_cases": session_cases}


# ---------------------------------------------------------------------------
# Charge schedules (published rates encoded independently)
# ---------------------------------------------------------------------------
def cfg(brokerage=20.0, stt_o=0.0, stt_f=0.0, ex_o=0.0, ex_f=0.0,
        sd_o=0.00003, sd_f=0.00002, sebi=0.000001, gst=0.18):
    return {
        "brokerage_per_order": brokerage,
        "stt_options_sell": stt_o,
        "stt_futures_sell": stt_f,
        "exchange_txn_options": ex_o,
        "exchange_txn_futures": ex_f,
        "stamp_duty_options_buy": sd_o,
        "stamp_duty_futures_buy": sd_f,
        "sebi_fee": sebi,
        "gst": gst,
    }


SCHEDULES = [
    {"id": "nse-fno-2023-04", "market": "equity_fno", "effective_from_ts": ts_ist(2023, 4, 1),
     "config": cfg(stt_o=0.0005, stt_f=0.0001, ex_o=0.0005, ex_f=0.000019)},
    {"id": "nse-fno-2024-10", "market": "equity_fno", "effective_from_ts": ts_ist(2024, 10, 1),
     "config": cfg(stt_o=0.001, stt_f=0.0002, ex_o=0.0003503, ex_f=0.0000173)},
    {"id": "nse-fno-2026-03", "market": "equity_fno", "effective_from_ts": ts_ist(2026, 3, 1),
     "config": cfg(stt_o=0.001, stt_f=0.0002, ex_o=0.0003553, ex_f=0.0000183)},
    {"id": "nse-fno-2026-04", "market": "equity_fno", "effective_from_ts": ts_ist(2026, 4, 1),
     "config": cfg(stt_o=0.0015, stt_f=0.0005, ex_o=0.0003553, ex_f=0.0000183)},
    {"id": "mcx-com-2026-04", "market": "mcx_non_agri", "effective_from_ts": ts_ist(2026, 4, 1),
     "config": cfg(stt_o=0.0005, stt_f=0.0001, ex_o=0.000418, ex_f=0.000021)},
    {"id": "mcx-com-agri-2026-04", "market": "mcx_agri", "effective_from_ts": ts_ist(2026, 4, 1),
     "config": cfg(stt_o=0.0, stt_f=0.0, ex_o=0.000418, ex_f=0.000021, sebi=0.0000001)},
]
SCHEDULE_BY_ID = {s["id"]: s for s in SCHEDULES}
SCHEDULE_ORDER = {s["id"]: i for i, s in enumerate(SCHEDULES)}


def schedule_for(market, ts):
    candidates = [s for s in SCHEDULES if s["market"] == market]
    chosen = None
    for s in candidates:
        if ts >= s["effective_from_ts"]:
            chosen = s
    return chosen or candidates[0]


def apply_overrides(base, overrides):
    out = dict(base)
    for k, v in (overrides or {}).items():
        if v is not None:
            out[k] = v
    return out


def leg_cost(c, segment, side, turnover):
    turnover = max(turnover, 0.0)
    brokerage = c["brokerage_per_order"]
    if segment == "options" and side == "sell":
        stt = turnover * c["stt_options_sell"]
        ex = turnover * c["exchange_txn_options"]
        stamp = 0.0
    elif segment == "options" and side == "buy":
        stt = 0.0
        ex = turnover * c["exchange_txn_options"]
        stamp = turnover * c["stamp_duty_options_buy"]
    elif segment == "futures" and side == "sell":
        stt = turnover * c["stt_futures_sell"]
        ex = turnover * c["exchange_txn_futures"]
        stamp = 0.0
    else:
        stt = 0.0
        ex = turnover * c["exchange_txn_futures"]
        stamp = turnover * c["stamp_duty_futures_buy"]
    sebi = turnover * c["sebi_fee"]
    gst = c["gst"] * (brokerage + ex + sebi)
    return {
        "brokerage": brokerage, "stt": stt, "exchange_txn": ex,
        "stamp_duty": stamp, "sebi_fee": sebi, "gst": gst,
    }


def breakdown_total(b):
    return b["brokerage"] + b["stt"] + b["exchange_txn"] + b["stamp_duty"] + b["sebi_fee"] + b["gst"]


def cost_vectors():
    selection = []
    for market in ("equity_fno", "mcx_non_agri", "mcx_agri"):
        ms = [s for s in SCHEDULES if s["market"] == market]
        probes = [
            ms[0]["effective_from_ts"] - 1,
            ms[0]["effective_from_ts"],
            ms[-1]["effective_from_ts"] - 1,
            ms[-1]["effective_from_ts"],
            ms[-1]["effective_from_ts"] + 1,
        ]
        for ts in probes:
            selection.append({"market": market, "ts": ts, "schedule_id": schedule_for(market, ts)["id"]})
    legs = []
    cases = [
        ("nse-fno-2026-04", "futures", "buy", 250000.0),
        ("nse-fno-2026-04", "futures", "sell", 250000.0),
        ("nse-fno-2026-04", "options", "buy", 125000.0),
        ("nse-fno-2026-04", "options", "sell", 125000.0),
        ("mcx-com-2026-04", "futures", "buy", 60000.0),
        ("mcx-com-2026-04", "futures", "sell", 60000.0),
        ("mcx-com-agri-2026-04", "options", "sell", 80000.0),
        ("mcx-com-agri-2026-04", "futures", "buy", 80000.0),
    ]
    for sid, seg, side, turnover in cases:
        b = leg_cost(SCHEDULE_BY_ID[sid]["config"], seg, side, turnover)
        legs.append({"schedule_id": sid, "segment": seg, "side": side, "turnover": turnover,
                     "breakdown": b, "total": breakdown_total(b)})
    round_trips = []
    for sid, seg, entry, exit_, qty in [
        ("nse-fno-2026-04", "futures", 2500.0, 2550.0, 100.0),
        ("mcx-com-agri-2026-04", "futures", 6000.0, 6100.0, 10.0),
    ]:
        c = SCHEDULE_BY_ID[sid]["config"]
        buy = leg_cost(c, seg, "buy", entry * qty)
        sell = leg_cost(c, seg, "sell", exit_ * qty)
        tot = {k: buy[k] + sell[k] for k in buy}
        round_trips.append({"schedule_id": sid, "segment": seg, "entry_price": entry,
                            "exit_price": exit_, "quantity": qty, "breakdown": tot,
                            "total": breakdown_total(tot)})
    return {"schedules": SCHEDULES, "selection": selection, "legs": legs, "round_trips": round_trips}


# ---------------------------------------------------------------------------
# Black-Scholes-Merton (Python standard library math.erf)
# ---------------------------------------------------------------------------
def norm_cdf(x):
    return 0.5 * (1.0 + math.erf(x / math.sqrt(2.0)))


def norm_pdf(x):
    return math.exp(-0.5 * x * x) / math.sqrt(2.0 * math.pi)


def bsm(spot, strike, rate, div, vol, t, is_call):
    if t <= 0.0 or vol <= 0.0 or spot <= 0.0 or strike <= 0.0:
        price = max(spot - strike, 0.0) if is_call else max(strike - spot, 0.0)
        if is_call:
            delta = 1.0 if spot > strike else 0.0
        else:
            delta = -1.0 if spot < strike else 0.0
        return {"price": price, "delta": delta, "gamma": 0.0, "vega": 0.0, "theta": 0.0, "rho": 0.0}
    sqrt_t = math.sqrt(t)
    d1 = (math.log(spot / strike) + (rate - div + 0.5 * vol * vol) * t) / (vol * sqrt_t)
    d2 = d1 - vol * sqrt_t
    dr = math.exp(-rate * t)
    dq = math.exp(-div * t)
    pdf = norm_pdf(d1)
    if is_call:
        price = spot * dq * norm_cdf(d1) - strike * dr * norm_cdf(d2)
        delta = dq * norm_cdf(d1)
        theta = (-spot * dq * pdf * vol / (2.0 * sqrt_t)
                 - rate * strike * dr * norm_cdf(d2)
                 + div * spot * dq * norm_cdf(d1))
        rho = strike * t * dr * norm_cdf(d2)
    else:
        price = strike * dr * norm_cdf(-d2) - spot * dq * norm_cdf(-d1)
        delta = dq * (norm_cdf(d1) - 1.0)
        theta = (-spot * dq * pdf * vol / (2.0 * sqrt_t)
                 + rate * strike * dr * norm_cdf(-d2)
                 - div * spot * dq * norm_cdf(-d1))
        rho = -strike * t * dr * norm_cdf(-d2)
    return {
        "price": max(price, 0.0), "delta": delta,
        "gamma": dq * pdf / (spot * vol * sqrt_t),
        "vega": spot * dq * pdf * sqrt_t,
        "theta": theta, "rho": rho,
    }


def greeks_vectors():
    inputs = [
        {"spot": 100.0, "strike": 100.0, "rate": 0.05, "dividend_yield": 0.0, "vol": 0.2, "time_to_expiry": 1.0, "is_call": True},
        {"spot": 100.0, "strike": 100.0, "rate": 0.05, "dividend_yield": 0.0, "vol": 0.2, "time_to_expiry": 1.0, "is_call": False},
        {"spot": 23450.0, "strike": 23500.0, "rate": 0.065, "dividend_yield": 0.012, "vol": 0.14, "time_to_expiry": 7.0 / 365.0, "is_call": True},
        {"spot": 25000.0, "strike": 24000.0, "rate": 0.06, "dividend_yield": 0.01, "vol": 0.25, "time_to_expiry": 90.0 / 365.0, "is_call": False},
        {"spot": 105.0, "strike": 100.0, "rate": 0.05, "dividend_yield": 0.0, "vol": 0.2, "time_to_expiry": 0.0, "is_call": True},
    ]
    cases = []
    for inp in inputs:
        expected = bsm(inp["spot"], inp["strike"], inp["rate"], inp["dividend_yield"],
                       inp["vol"], inp["time_to_expiry"], inp["is_call"])
        cases.append({"input": inp, "expected": expected})
    # Implied vol round-trips from prices computed outside the Rust solver.
    iv_cases = []
    for vol in (0.08, 0.15, 0.25, 0.6):
        for is_call in (True, False):
            price = bsm(100.0, 100.0, 0.05, 0.0, vol, 1.0, is_call)["price"]
            iv_cases.append({"price": price, "spot": 100.0, "strike": 100.0, "rate": 0.05,
                             "dividend_yield": 0.0, "time_to_expiry": 1.0, "is_call": is_call, "vol": vol})
    return {"cases": cases, "implied_vol_cases": iv_cases,
            "invalid_iv_cases": [
                {"price": 200.0, "spot": 100.0, "strike": 100.0, "rate": 0.05, "dividend_yield": 0.0, "time_to_expiry": 1.0, "is_call": True},
                {"price": 0.0, "spot": 100.0, "strike": 100.0, "rate": 0.05, "dividend_yield": 0.0, "time_to_expiry": 1.0, "is_call": False},
            ]}


# ---------------------------------------------------------------------------
# Expiry payoff / BSM Greeks for option strategies
# ---------------------------------------------------------------------------
def intrinsic(kind, s, k):
    return max(s - k, 0.0) if kind == "call" else max(k - s, 0.0)


def payoff_of(legs, s):
    total = 0.0
    for l in legs:
        sign = 1.0 if l["action"] == "buy" else -1.0
        total += sign * l["qty"] * (intrinsic(l["type"], s, l["strike"]) - l["premium"])
    return total


def payoff_vector(case):
    spot = case["spot"]
    legs = case["legs"]
    rng = case["price_range_pct"]
    steps = case["price_steps"]
    lo, hi = spot * (1 - rng / 100.0), spot * (1 + rng / 100.0)
    grid = [lo + (hi - lo) * i / (steps - 1) for i in range(steps)]
    net_premium = sum((1.0 if l["action"] == "buy" else -1.0) * l["qty"] * l["premium"] for l in legs)
    pnl = [payoff_of(legs, s) for s in grid]
    strikes = sorted(set(l["strike"] for l in legs))
    candidates = [0.0] + strikes + grid
    vals = [payoff_of(legs, s) for s in candidates]
    net_calls = sum((1.0 if l["action"] == "buy" else -1.0) * l["qty"]
                    for l in legs if l["type"] == "call")
    unbounded_profit = net_calls > 1e-9
    unbounded_loss = net_calls < -1e-9
    max_profit = None if unbounded_profit else max(vals)
    max_loss = None if unbounded_loss else min(vals)

    bounds = [0.0] + strikes
    roots = []
    for a, b in zip(bounds, bounds[1:]):
        fa, fb = payoff_of(legs, a), payoff_of(legs, b)
        if abs(fa) <= 1e-9:
            roots.append(a)
        if fa * fb < 0:
            roots.append(a + (b - a) * fa / (fa - fb))
        if abs(fb) <= 1e-9:
            roots.append(b)
    if abs(net_calls) > 1e-12:
        last = bounds[-1]
        root = last - payoff_of(legs, last) / net_calls
        if root > last + 1e-9:
            roots.append(root)
    roots = sorted(r for r in roots if math.isfinite(r) and r >= 0.0)
    dedup = []
    for r in roots:
        if not dedup or abs(r - dedup[-1]) > 1e-6:
            dedup.append(r)

    expected = {
        "net_premium": net_premium,
        "max_profit": max_profit,
        "max_loss": max_loss,
        "unbounded_profit": unbounded_profit,
        "unbounded_loss": unbounded_loss,
        "breakevens": dedup,
        "expiry_pnl": pnl,
        "expiry_spot": grid,
    }

    if case.get("days_to_expiry") is not None and all(l.get("iv") is not None for l in legs):
        days = case["days_to_expiry"]
        passed = case.get("days_passed", 0.0)
        t_years = max(days - passed, 0.0) / 365.0
        rate = case["rate"]
        div = case["dividend_yield"]
        agg = {"delta": 0.0, "gamma": 0.0, "vega": 0.0, "theta": 0.0, "rho": 0.0}
        leg_greeks = []
        for l in legs:
            g = bsm(spot, l["strike"], rate, div, l["iv"], t_years, l["type"] == "call")
            w = (1.0 if l["action"] == "buy" else -1.0) * l["qty"]
            for k in agg:
                agg[k] += g[k] * w
            leg_greeks.append({"price": g["price"], "greeks": g})
        shifts = [-case["iv_shift_pct"], 0.0, case["iv_shift_pct"]] if case["iv_shift_pct"] > 0 else [0.0]
        value = []
        pnl_mat = []
        for s in grid:
            row = []
            prow = []
            for shift in shifts:
                v = 0.0
                for l in legs:
                    iv = max(l["iv"] * (1.0 + shift / 100.0), 0.0001)
                    w = (1.0 if l["action"] == "buy" else -1.0) * l["qty"]
                    v += w * bsm(s, l["strike"], rate, div, iv, t_years, l["type"] == "call")["price"]
                row.append(v)
                prow.append(v - net_premium)
            value.append(row)
            pnl_mat.append(prow)
        expected["greeks_net"] = agg
        expected["greeks_legs"] = leg_greeks
        expected["scenario_spots"] = grid
        expected["scenario_iv_shifts_pct"] = shifts
        expected["scenario_value"] = value
        expected["scenario_pnl"] = pnl_mat
    return expected


def payoff_vectors():
    cases = [
        {
            "name": "bull_call_spread",
            "spot": 100.0, "price_range_pct": 10.0, "price_steps": 21,
            "rate": 0.065, "dividend_yield": 0.0, "iv_shift_pct": 10.0,
            "legs": [
                {"action": "buy", "type": "call", "strike": 100.0, "premium": 6.0, "qty": 1.0},
                {"action": "sell", "type": "call", "strike": 105.0, "premium": 2.0, "qty": 1.0},
            ],
        },
        {
            "name": "short_straddle",
            "spot": 100.0, "price_range_pct": 10.0, "price_steps": 21,
            "rate": 0.065, "dividend_yield": 0.0, "iv_shift_pct": 10.0,
            "legs": [
                {"action": "sell", "type": "call", "strike": 100.0, "premium": 5.0, "qty": 1.0},
                {"action": "sell", "type": "put", "strike": 100.0, "premium": 4.0, "qty": 1.0},
            ],
        },
        {
            "name": "long_put_double",
            "spot": 100.0, "price_range_pct": 20.0, "price_steps": 11,
            "rate": 0.065, "dividend_yield": 0.0, "iv_shift_pct": 10.0,
            "legs": [
                {"action": "buy", "type": "put", "strike": 100.0, "premium": 4.0, "qty": 2.0},
            ],
        },
        {
            "name": "bull_call_spread_with_greeks",
            "spot": 100.0, "price_range_pct": 10.0, "price_steps": 11,
            "days_to_expiry": 30.0, "days_passed": 5.0, "rate": 0.065,
            "dividend_yield": 0.0, "iv_shift_pct": 10.0,
            "legs": [
                {"action": "buy", "type": "call", "strike": 100.0, "premium": 4.0, "qty": 2.0, "iv": 0.22},
                {"action": "sell", "type": "call", "strike": 105.0, "premium": 2.0, "qty": 2.0, "iv": 0.24},
            ],
        },
    ]
    for c in cases:
        c["expected"] = payoff_vector(c)
    return {"cases": cases}


# ---------------------------------------------------------------------------
# Backtest simulation (documented semantics)
# ---------------------------------------------------------------------------
QTY_EPS = 1e-9
IST_OFFSET = 19_800


def ist_day(ts):
    return (ts + IST_OFFSET) // 86_400


def units_at(config, ts):
    contract = config.get("contract")
    if not contract:
        return config["qty"]
    size = contract["lot_size"]
    for change in contract.get("lot_changes", []):
        if ts >= change["from_ts"]:
            size = change["lot_size"]
        else:
            break
    return contract["lots"] * size


def capacity(config, bar):
    pct = config.get("max_participation_pct")
    if pct is None:
        return math.inf
    return max(bar["volume"] * pct / 100.0, 0.0)


def add_breakdown(total, leg):
    for k in total:
        total[k] += leg[k]


def simulate(case):
    config = case["config"]
    bars = case["bars"]
    actions = {int(k): v for k, v in case["actions"].items()}
    slip = config["slippage_bps"] / 10_000.0
    market = config["market"]
    segment = config["segment"]
    pinned = config.get("cost_schedule", "auto")
    overrides = config.get("cost_overrides") or {}

    cash = config["initial_equity"]
    position = None
    pending_entry = None
    pending_exit = False
    trades = []
    curve = []
    breakdown = {"brokerage": 0.0, "stt": 0.0, "exchange_txn": 0.0,
                 "stamp_duty": 0.0, "sebi_fee": 0.0, "gst": 0.0}
    slippage_cost = 0.0
    schedules_used = []
    total_fills = 0
    capped_fills = 0
    zero_capacity_bars = 0
    unfilled_at_end = 0.0
    force_exit_capped = False
    expired_in_position = False

    def rates(ts):
        sched = SCHEDULE_BY_ID[pinned] if pinned != "auto" else schedule_for(market, ts)
        return sched, apply_overrides(sched["config"], overrides)

    def buy(ts, price, qty):
        nonlocal slippage_cost
        exec_price = price * (1.0 + slip)
        sched, c = rates(ts)
        leg = leg_cost(c, segment, "buy", exec_price * qty)
        slippage_cost += (exec_price - price) * qty
        return exec_price, leg, sched

    def sell(ts, price, qty):
        nonlocal slippage_cost
        exec_price = price * (1.0 - slip)
        sched, c = rates(ts)
        leg = leg_cost(c, segment, "sell", exec_price * qty)
        slippage_cost += (price - exec_price) * qty
        return exec_price, leg, sched

    def record_sched(sched):
        if sched["id"] not in schedules_used:
            schedules_used.append(sched["id"])

    def finalize(pos, ts):
        entry_price = pos["entry_notional"] / pos["orig_qty"]
        exit_price = pos["exit_notional"] / pos["orig_qty"]
        gross = pos["exit_notional"] - pos["entry_notional"]
        costs = pos["entry_cost"] + pos["exit_cost"]
        trades.append({
            "entry_ts": pos["entry_ts"], "entry_price": entry_price,
            "exit_ts": ts, "exit_price": exit_price, "qty": pos["orig_qty"],
            "gross_pnl": gross, "costs": costs, "entry_cost": pos["entry_cost"],
            "exit_cost": pos["exit_cost"], "fills": pos["entry_fills"] + pos["exit_fills"],
            "net_pnl": gross - costs,
        })

    for i, bar in enumerate(bars):
        if pending_entry is not None:
            pe = pending_entry
            cap = capacity(config, bar)
            fill_qty = min(pe["remaining"], cap)
            if fill_qty > 0.0 and math.isfinite(fill_qty):
                exec_price, leg, sched = buy(bar["ts"], bar["open"], fill_qty)
                leg_total = breakdown_total(leg)
                cash -= exec_price * fill_qty + leg_total
                add_breakdown(breakdown, leg)
                record_sched(sched)
                total_fills += 1
                if position is None:
                    position = {"entry_ts": bar["ts"], "orig_qty": 0.0, "open_qty": 0.0,
                                "entry_notional": 0.0, "entry_cost": 0.0, "entry_fills": 0,
                                "exit_notional": 0.0, "exit_cost": 0.0, "exit_fills": 0}
                position["orig_qty"] += fill_qty
                position["open_qty"] += fill_qty
                position["entry_notional"] += exec_price * fill_qty
                position["entry_cost"] += leg_total
                position["entry_fills"] += 1
                pe["remaining"] -= fill_qty
                if pe["remaining"] > QTY_EPS:
                    capped_fills += 1
                else:
                    pending_entry = None
            else:
                zero_capacity_bars += 1
        elif pending_exit:
            if position is not None:
                cap = capacity(config, bar)
                fill_qty = min(position["open_qty"], cap)
                if fill_qty > 0.0 and math.isfinite(fill_qty):
                    exec_price, leg, sched = sell(bar["ts"], bar["open"], fill_qty)
                    leg_total = breakdown_total(leg)
                    cash += exec_price * fill_qty - leg_total
                    add_breakdown(breakdown, leg)
                    record_sched(sched)
                    total_fills += 1
                    position["exit_notional"] += exec_price * fill_qty
                    position["exit_cost"] += leg_total
                    position["exit_fills"] += 1
                    position["open_qty"] -= fill_qty
                    if position["open_qty"] <= QTY_EPS:
                        position["open_qty"] = 0.0
                        finalize(position, bar["ts"])
                        position = None
                        pending_exit = False
                    else:
                        capped_fills += 1
                else:
                    zero_capacity_bars += 1
            else:
                pending_exit = False

        is_last = i + 1 == len(bars)
        contract = config.get("contract")
        expiry_settlement = bool(contract and ist_day(bar["ts"]) == ist_day(contract["expiry_ts"]))
        if is_last and (config["close_at_end"] or expiry_settlement):
            if pending_entry is not None and pending_entry["remaining"] > QTY_EPS:
                unfilled_at_end += pending_entry["remaining"]
            pending_entry = None
            if position is not None:
                pos = position
                cap = capacity(config, bar)
                if pos["open_qty"] > cap + QTY_EPS and math.isfinite(cap):
                    force_exit_capped = True
                qty = pos["open_qty"]
                exec_price, leg, sched = sell(bar["ts"], bar["close"], qty)
                leg_total = breakdown_total(leg)
                cash += exec_price * qty - leg_total
                add_breakdown(breakdown, leg)
                record_sched(sched)
                total_fills += 1
                pos["exit_notional"] += exec_price * qty
                pos["exit_cost"] += leg_total
                pos["exit_fills"] += 1
                pos["open_qty"] = 0.0
                finalize(pos, bar["ts"])
                position = None
                pending_exit = False
                if expiry_settlement:
                    expired_in_position = True

        equity = cash + position["open_qty"] * bar["close"] if position is not None else cash
        curve.append([bar["ts"], equity])

        if not is_last:
            action = actions.get(i)
            if action == "enter":
                if position is None and pending_entry is None and not pending_exit:
                    qty = units_at(config, bar["ts"])
                    if math.isfinite(qty) and qty > 0.0:
                        pending_entry = {"remaining": qty}
            elif action == "exit":
                if position is not None and not pending_exit:
                    pending_entry = None
                    pending_exit = True

    final_equity = curve[-1][1] if curve else config["initial_equity"]
    total_return_pct = ((final_equity / config["initial_equity"] - 1.0) * 100.0
                        if config["initial_equity"] > 0 else 0.0)
    peak = max(config["initial_equity"], curve[0][1] if curve else config["initial_equity"])
    max_dd = 0.0
    for _, equity in curve:
        if equity > peak:
            peak = equity
        if peak > 0.0:
            dd = (peak - equity) / peak * 100.0
            if dd > max_dd:
                max_dd = dd
    total_costs = breakdown_total(breakdown)
    schedules_used.sort(key=lambda sid: SCHEDULE_ORDER[sid])

    warnings_contains = []
    if config.get("max_participation_pct") is not None:
        if capped_fills > 0:
            warnings_contains.append("truncated")
        if zero_capacity_bars > 0:
            warnings_contains.append("insufficient volume")
        if force_exit_capped:
            warnings_contains.append("forced exit")
        if unfilled_at_end > QTY_EPS:
            warnings_contains.append("unfilled at the end")
    if expired_in_position:
        warnings_contains.append("expiry session close")
    if contract and contract.get("lot_changes"):
        warnings_contains.append("lot-size revision")
    if pinned == "auto" and bars:
        earliest = next(s for s in SCHEDULES if s["market"] == market)
        if bars[0]["ts"] < earliest["effective_from_ts"]:
            warnings_contains.append("earliest cost schedule")

    expected = {
        "trades": trades,
        "final_equity": final_equity,
        "total_return_pct": total_return_pct,
        "max_drawdown_pct": max_dd,
        "total_costs": total_costs,
        "cost_breakdown": breakdown,
        "slippage_cost": slippage_cost,
        "total_friction": total_costs + slippage_cost,
        "equity_curve": curve,
        "execution": {
            "fills": total_fills,
            "market": market,
            "segment": segment,
            "cost_schedule": pinned,
            "cost_schedules_used": schedules_used,
        },
        "warnings_contains": warnings_contains,
        "expired_in_position": expired_in_position,
    }
    if contract:
        expected["contract"] = {
            "expiry_ts": contract["expiry_ts"], "lots": contract["lots"],
            "lot_size": contract["lot_size"],
            "lot_changes": contract.get("lot_changes", []),
            "expired_in_position": expired_in_position,
        }
    return expected


def bar(ts, o, h, l, c, v):
    return {"ts": ts, "open": o, "high": h, "low": l, "close": c, "volume": v}


def backtest_cases():
    cases = []

    # A: single closed trade with slippage, costs, drawdown over the curve.
    t0 = ts_ist(2026, 4, 27, 9, 15)
    bars_a = [
        bar(t0 + 0, 100.0, 102.0, 99.0, 101.0, 1000.0),
        bar(t0 + 300, 102.0, 104.0, 101.0, 103.0, 1000.0),
        bar(t0 + 600, 104.0, 105.0, 102.0, 103.0, 1000.0),
        bar(t0 + 900, 105.0, 106.0, 103.0, 104.0, 1000.0),
        bar(t0 + 1200, 106.0, 109.0, 105.0, 108.0, 1000.0),
        bar(t0 + 1500, 107.0, 108.0, 105.0, 106.0, 1000.0),
    ]
    cases.append({
        "name": "closed_trade_slippage_drawdown",
        "bars": bars_a,
        "actions": {"0": "enter", "2": "exit"},
        "config": {
            "initial_equity": 200000.0, "qty": 10.0, "slippage_bps": 10.0,
            "segment": "futures", "market": "equity_fno",
            "cost_schedule": "nse-fno-2026-04", "close_at_end": True,
        },
    })

    # B: partial entry across a zero-volume bar and partial exit across two bars.
    t0 = ts_ist(2026, 4, 28, 9, 15)
    bars_b = [
        bar(t0 + 0, 100.0, 102.0, 99.0, 101.0, 100.0),
        bar(t0 + 300, 101.0, 103.0, 100.0, 102.0, 100.0),
        bar(t0 + 600, 102.0, 104.0, 101.0, 103.0, 0.0),
        bar(t0 + 900, 104.0, 106.0, 103.0, 105.0, 100.0),
        bar(t0 + 1200, 108.0, 109.0, 106.0, 107.0, 100.0),
        bar(t0 + 1500, 110.0, 112.0, 109.0, 111.0, 100.0),
        bar(t0 + 1800, 112.0, 113.0, 110.0, 111.0, 100.0),
    ]
    cases.append({
        "name": "partial_fills_zero_volume",
        "bars": bars_b,
        "actions": {"0": "enter", "3": "exit"},
        "config": {
            "initial_equity": 100000.0, "qty": 10.0, "slippage_bps": 5.0,
            "segment": "futures", "market": "equity_fno",
            "cost_schedule": "nse-fno-2026-04", "close_at_end": True,
            "max_participation_pct": 5.0,
        },
    })

    # C: forced exit at final close exceeds the participation cap.
    t0 = ts_ist(2026, 4, 29, 9, 15)
    bars_c = [
        bar(t0 + 0, 100.0, 102.0, 99.0, 101.0, 100.0),
        bar(t0 + 300, 101.0, 103.0, 100.0, 102.0, 100.0),
        bar(t0 + 600, 102.0, 104.0, 101.0, 103.0, 100.0),
        bar(t0 + 900, 104.0, 106.0, 103.0, 105.0, 100.0),
        bar(t0 + 1200, 106.0, 108.0, 105.0, 107.0, 100.0),
    ]
    cases.append({
        "name": "forced_exit_over_cap",
        "bars": bars_c,
        "actions": {"0": "enter"},
        "config": {
            "initial_equity": 100000.0, "qty": 10.0, "slippage_bps": 3.0,
            "segment": "futures", "market": "equity_fno",
            "cost_schedule": "nse-fno-2026-04", "close_at_end": True,
            "max_participation_pct": 5.0,
        },
    })

    # D: contract expiry settlement across an IST/UTC date boundary.
    # Last bar is 2026-12-29 00:10 IST (2026-12-28 18:40 UTC); expiry_ts is
    # 2026-12-29 15:30 IST (2026-12-29 10:00 UTC): same IST day, different UTC day.
    t_a = ts_ist(2026, 12, 28, 23, 50)
    t_b = ts_ist(2026, 12, 29, 0, 5)
    t_c = ts_ist(2026, 12, 29, 0, 10)
    expiry_d = ts_ist(2026, 12, 29, 15, 30)
    bars_d = [
        bar(t_a, 200.0, 202.0, 199.0, 201.0, 10000.0),
        bar(t_b, 202.0, 205.0, 201.0, 204.0, 10000.0),
        bar(t_c, 205.0, 212.0, 204.0, 210.0, 10000.0),
    ]
    cases.append({
        "name": "contract_expiry_settlement_ist_boundary",
        "bars": bars_d,
        "actions": {"0": "enter"},
        "config": {
            "initial_equity": 500000.0, "qty": 1.0, "slippage_bps": 0.0,
            "segment": "options", "market": "equity_fno",
            "cost_schedule": "nse-fno-2026-04", "close_at_end": False,
            "contract": {
                "expiry_ts": expiry_d, "lots": 2, "lot_size": 25.0,
                "lot_changes": [{"from_ts": t_b, "lot_size": 50.0}],
            },
        },
    })

    # E: lot-size revision applies to a second entry; expiry settles the second.
    t0 = ts_ist(2026, 12, 28, 9, 15)
    ts_e = [t0 + i * 300 for i in range(7)]
    bars_e = [bar(ts_e[i], 100.0, 101.0, 99.0, 100.0, 10000.0) for i in range(7)]
    expiry_e = ts_e[6]
    cases.append({
        "name": "contract_lot_change_second_entry",
        "bars": bars_e,
        "actions": {"0": "enter", "2": "exit", "4": "enter"},
        "config": {
            "initial_equity": 200000.0, "qty": 1.0, "slippage_bps": 0.0,
            "segment": "futures", "market": "equity_fno",
            "cost_schedule": "nse-fno-2026-04", "close_at_end": True,
            "contract": {
                "expiry_ts": expiry_e, "lots": 1, "lot_size": 50.0,
                "lot_changes": [{"from_ts": ts_e[4], "lot_size": 100.0}],
            },
        },
    })

    # F: auto cost schedule switches between entry and exit across 2026-04-01 IST.
    apr = ts_ist(2026, 4, 1, 0, 0)
    ts_f = [apr - 1000, apr - 1, apr, apr + 1]
    bars_f = [bar(ts, 100.0, 101.0, 99.0, 100.0, 1000.0) for ts in ts_f]
    cases.append({
        "name": "auto_schedule_switch",
        "bars": bars_f,
        "actions": {"0": "enter", "2": "exit"},
        "config": {
            "initial_equity": 100000.0, "qty": 10.0, "slippage_bps": 0.0,
            "segment": "futures", "market": "equity_fno",
            "cost_schedule": "auto", "close_at_end": True,
        },
    })

    # G: MCX agri futures with overrides and early auto-mode warning.
    t0 = ts_ist(2026, 4, 27, 10, 0)
    bars_g = [
        bar(t0, 6000.0, 6010.0, 5990.0, 6005.0, 10000.0),
        bar(t0 + 300, 6005.0, 6020.0, 6000.0, 6015.0, 10000.0),
        bar(t0 + 600, 6015.0, 6030.0, 6010.0, 6025.0, 10000.0),
        bar(t0 + 900, 6030.0, 6040.0, 6020.0, 6035.0, 10000.0),
    ]
    cases.append({
        "name": "mcx_agri_overrides",
        "bars": bars_g,
        "actions": {"0": "enter"},
        "config": {
            "initial_equity": 100000.0, "qty": 1.0, "slippage_bps": 2.0,
            "segment": "futures", "market": "mcx_agri",
            "cost_schedule": "auto", "close_at_end": True,
            "cost_overrides": {"brokerage_per_order": 0.0, "gst": 0.18},
        },
    })

    for c in cases:
        c["expected"] = simulate(c)
    return {"cases": cases}


def main():
    doc = {
        "description": "Independent Python-generated golden vectors for mp-engine",
        "tolerance": {
            "calendar": 0,
            "costs_abs": 1e-8,
            "greeks_rel": 1e-5,
            "payoff_abs": 1e-6,
            "backtest_rel": 1e-7,
        },
        "calendar": calendar_vectors(),
        "costs": cost_vectors(),
        "greeks": greeks_vectors(),
        "payoff": payoff_vectors(),
        "backtests": backtest_cases(),
    }
    out = Path(__file__).with_name("engine_vectors.json")
    out.write_text(json.dumps(doc, indent=2) + "\n", encoding="utf-8")
    print(f"wrote {out} ({out.stat().st_size} bytes)")


if __name__ == "__main__":
    main()
