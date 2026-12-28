//! Indian derivatives cost model with effective-dated schedules.
//!
//! Rates are fractions (0.001 = 0.1%). The schedule in force for a fill is
//! selected from the market and the bar timestamp ([`schedule_for`]) unless a
//! run pins one explicitly. Schedules encode published rate revisions for two
//! markets: NSE equity F&O ([`CostMarket::EquityFno`]) and MCX commodity
//! derivatives ([`CostMarket::McxNonAgri`], [`CostMarket::McxAgri`]).
//!
//! NSE F&O schedules:
//!
//! | schedule            | effective (IST) | STT options sell | STT futures sell | NSE txn options | NSE txn futures |
//! |---------------------|-----------------|------------------|------------------|-----------------|-----------------|
//! | `nse-fno-2023-04`   | 2023-04-01      | 0.05% premium    | 0.01% notional   | 0.05% premium   | 0.0019% notional|
//! | `nse-fno-2024-10`   | 2024-10-01      | 0.10% premium    | 0.02% notional   | 0.03503% premium| 0.00173% notional|
//! | `nse-fno-2026-03`   | 2026-03-01      | 0.10% premium    | 0.02% notional   | 0.03553% premium| 0.00183% notional|
//! | `nse-fno-2026-04`   | 2026-04-01      | 0.15% premium    | 0.05% notional   | 0.03553% premium| 0.00183% notional|
//!
//! MCX commodity schedules (published rates as of 2026-04):
//!
//! | schedule               | effective (IST) | CTT options sell | CTT futures sell | MCX txn options | MCX txn futures | SEBI fee |
//! |------------------------|-----------------|------------------|------------------|-----------------|-----------------|----------|
//! | `mcx-com-2026-04`      | 2026-04-01      | 0.05% premium    | 0.01% notional   | 0.0418% premium | 0.0021% notional| ₹10/crore|
//! | `mcx-com-agri-2026-04` | 2026-04-01      | exempt (0)       | exempt (0)       | 0.0418% premium | 0.0021% notional| ₹1/crore |
//!
//! Stamp duty (0.003% options / 0.002% futures, buy side), GST (18% on
//! brokerage + exchange txn + SEBI) and flat ₹20 brokerage per executed order
//! are held constant across schedules. Verify rates against the latest
//! exchange, SEBI and broker circulars before production use; every component
//! can be overridden per run via [`CostOverrides`]. IPFT charges and STT on
//! exercised options are not modelled, and NSE Commodities (NSE's separate
//! commodity segment with lower transaction charges) is not modelled.

use serde::{Deserialize, Serialize};

/// Derivatives segment being traded.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Segment {
    /// Options: `turnover` is premium × quantity.
    Options,
    /// Futures: `turnover` is price × lot quantity.
    Futures,
}

/// Exchange/market whose charge schedule applies to a run.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum CostMarket {
    /// NSE/BSE equity derivatives (STT, NSE transaction charges).
    #[default]
    EquityFno,
    /// MCX non-agri commodities (bullion, energy, base metals): CTT applies.
    McxNonAgri,
    /// MCX agri commodities: CTT exempt, SEBI fee ₹1 per crore.
    McxAgri,
}

impl CostMarket {
    pub fn as_str(&self) -> &'static str {
        match self {
            CostMarket::EquityFno => "equity_fno",
            CostMarket::McxNonAgri => "mcx_non_agri",
            CostMarket::McxAgri => "mcx_agri",
        }
    }

    /// Parses the wire labels written by [`CostMarket::as_str`].
    pub fn parse(s: &str) -> Option<CostMarket> {
        match s {
            "equity_fno" => Some(CostMarket::EquityFno),
            "mcx_non_agri" => Some(CostMarket::McxNonAgri),
            "mcx_agri" => Some(CostMarket::McxAgri),
            _ => None,
        }
    }

    /// True for MCX commodity markets.
    pub fn is_commodity(&self) -> bool {
        matches!(self, CostMarket::McxNonAgri | CostMarket::McxAgri)
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Side {
    Buy,
    Sell,
}

/// Charge schedule for one effective period. All rates are fractions.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct CostConfig {
    /// Flat brokerage per executed order (₹ per order).
    pub brokerage_per_order: f64,
    /// STT on options, sell side, fraction of premium.
    pub stt_options_sell: f64,
    /// STT on futures, sell side, fraction of notional.
    pub stt_futures_sell: f64,
    /// Exchange transaction charge on options, fraction of premium.
    pub exchange_txn_options: f64,
    /// Exchange transaction charge on futures, fraction of notional.
    pub exchange_txn_futures: f64,
    /// Stamp duty on options, buy side, fraction of premium.
    pub stamp_duty_options_buy: f64,
    /// Stamp duty on futures, buy side, fraction of notional.
    pub stamp_duty_futures_buy: f64,
    /// SEBI turnover fee, fraction of turnover (both sides).
    pub sebi_fee: f64,
    /// GST rate applied on (brokerage + exchange transaction charge + SEBI fee).
    pub gst: f64,
}

impl Default for CostConfig {
    fn default() -> Self {
        // Current NSE F&O schedule (`nse-fno-2026-04`).
        COST_SCHEDULES
            .iter()
            .rev()
            .find(|s| s.market == CostMarket::EquityFno)
            .expect("equity F&O schedule exists")
            .config
    }
}

/// One effective-dated cost schedule for a market.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct CostSchedule {
    /// Stable identifier persisted in reports and run provenance.
    pub id: &'static str,
    /// Market this schedule belongs to.
    pub market: CostMarket,
    /// First instant (UTC epoch seconds) at which this schedule applies;
    /// corresponds to 00:00 IST on the effective date.
    pub effective_from_ts: i64,
    /// Effective date label (IST, `YYYY-MM-DD`).
    pub effective_from: &'static str,
    pub config: CostConfig,
}

/// Schedules sorted by market and, within a market, by `effective_from_ts`
/// ascending. Equity F&O schedules come first so the legacy lookups are stable.
pub static COST_SCHEDULES: [CostSchedule; 6] = [
    CostSchedule {
        id: "nse-fno-2023-04",
        market: CostMarket::EquityFno,
        effective_from_ts: 1_680_287_400, // 2023-04-01 00:00 IST
        effective_from: "2023-04-01",
        config: CostConfig {
            brokerage_per_order: 20.0,
            stt_options_sell: 0.0005,        // 0.05% of premium
            stt_futures_sell: 0.0001,        // 0.01% of notional
            exchange_txn_options: 0.0005,    // 0.05% of premium
            exchange_txn_futures: 0.000019,  // 0.0019% of notional
            stamp_duty_options_buy: 0.00003, // 0.003% of premium
            stamp_duty_futures_buy: 0.00002, // 0.002% of notional
            sebi_fee: 0.000001,              // 0.0001% of turnover
            gst: 0.18,
        },
    },
    CostSchedule {
        id: "nse-fno-2024-10",
        market: CostMarket::EquityFno,
        effective_from_ts: 1_727_721_000, // 2024-10-01 00:00 IST
        effective_from: "2024-10-01",
        config: CostConfig {
            brokerage_per_order: 20.0,
            stt_options_sell: 0.001,         // 0.1% of premium
            stt_futures_sell: 0.0002,        // 0.02% of notional
            exchange_txn_options: 0.0003503, // 0.03503% of premium
            exchange_txn_futures: 0.0000173, // 0.00173% of notional
            stamp_duty_options_buy: 0.00003,
            stamp_duty_futures_buy: 0.00002,
            sebi_fee: 0.000001,
            gst: 0.18,
        },
    },
    CostSchedule {
        id: "nse-fno-2026-03",
        market: CostMarket::EquityFno,
        effective_from_ts: 1_772_303_400, // 2026-03-01 00:00 IST
        effective_from: "2026-03-01",
        config: CostConfig {
            brokerage_per_order: 20.0,
            stt_options_sell: 0.001,         // 0.1% of premium
            stt_futures_sell: 0.0002,        // 0.02% of notional
            exchange_txn_options: 0.0003553, // 0.03553% of premium
            exchange_txn_futures: 0.0000183, // 0.00183% of notional
            stamp_duty_options_buy: 0.00003,
            stamp_duty_futures_buy: 0.00002,
            sebi_fee: 0.000001,
            gst: 0.18,
        },
    },
    CostSchedule {
        id: "nse-fno-2026-04",
        market: CostMarket::EquityFno,
        effective_from_ts: 1_774_981_800, // 2026-04-01 00:00 IST
        effective_from: "2026-04-01",
        config: CostConfig {
            brokerage_per_order: 20.0,
            stt_options_sell: 0.0015,        // 0.15% of premium
            stt_futures_sell: 0.0005,        // 0.05% of notional
            exchange_txn_options: 0.0003553, // 0.03553% of premium
            exchange_txn_futures: 0.0000183, // 0.00183% of notional
            stamp_duty_options_buy: 0.00003,
            stamp_duty_futures_buy: 0.00002,
            sebi_fee: 0.000001,
            gst: 0.18,
        },
    },
    CostSchedule {
        id: "mcx-com-2026-04",
        market: CostMarket::McxNonAgri,
        effective_from_ts: 1_774_981_800, // 2026-04-01 00:00 IST
        effective_from: "2026-04-01",
        config: CostConfig {
            brokerage_per_order: 20.0,
            stt_options_sell: 0.0005,        // CTT 0.05% of premium on sell
            stt_futures_sell: 0.0001,        // CTT 0.01% of notional on sell
            exchange_txn_options: 0.000418,  // MCX 0.0418% of premium
            exchange_txn_futures: 0.000021,  // MCX 0.0021% of notional
            stamp_duty_options_buy: 0.00003, // 0.003% of premium on buy
            stamp_duty_futures_buy: 0.00002, // 0.002% of notional on buy
            sebi_fee: 0.000001,              // ₹10 per crore
            gst: 0.18,
        },
    },
    CostSchedule {
        id: "mcx-com-agri-2026-04",
        market: CostMarket::McxAgri,
        effective_from_ts: 1_774_981_800, // 2026-04-01 00:00 IST
        effective_from: "2026-04-01",
        config: CostConfig {
            brokerage_per_order: 20.0,
            stt_options_sell: 0.0,           // CTT exempt on agri
            stt_futures_sell: 0.0,           // CTT exempt on agri
            exchange_txn_options: 0.000418,  // MCX 0.0418% of premium
            exchange_txn_futures: 0.000021,  // MCX 0.0021% of notional
            stamp_duty_options_buy: 0.00003, // 0.003% of premium on buy
            stamp_duty_futures_buy: 0.00002, // 0.002% of notional on buy
            sebi_fee: 0.0000001,             // ₹1 per crore (agri)
            gst: 0.18,
        },
    },
];

/// Earliest schedule defined for `market`.
pub fn earliest_schedule(market: CostMarket) -> &'static CostSchedule {
    COST_SCHEDULES
        .iter()
        .find(|s| s.market == market)
        .expect("every CostMarket has at least one schedule")
}

/// Schedule for `market` in force at `ts` (UTC epoch seconds); before the first
/// effective date the earliest schedule for that market is returned and is the
/// caller's cue to warn.
pub fn schedule_for(market: CostMarket, ts: i64) -> &'static CostSchedule {
    for s in COST_SCHEDULES.iter().rev() {
        if s.market == market && ts >= s.effective_from_ts {
            return s;
        }
    }
    earliest_schedule(market)
}

/// Equity F&O schedule in force at `ts`. Prefer [`schedule_for`], which is
/// market-aware; this wrapper keeps the NSE F&O call sites unchanged.
pub fn schedule_for_ts(ts: i64) -> &'static CostSchedule {
    schedule_for(CostMarket::EquityFno, ts)
}

/// Looks up a schedule by its stable id (e.g. `nse-fno-2024-10`).
pub fn find_schedule(id: &str) -> Option<&'static CostSchedule> {
    COST_SCHEDULES.iter().find(|s| s.id == id)
}

/// Per-run overrides layered on top of the selected schedule. `None` keeps the
/// schedule value.
#[derive(Debug, Clone, Copy, Default, PartialEq, Serialize, Deserialize)]
pub struct CostOverrides {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub brokerage_per_order: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub stt_options_sell: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub stt_futures_sell: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub exchange_txn_options: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub exchange_txn_futures: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub stamp_duty_options_buy: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub stamp_duty_futures_buy: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sebi_fee: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub gst: Option<f64>,
}

impl CostOverrides {
    pub fn is_empty(&self) -> bool {
        self.brokerage_per_order.is_none()
            && self.stt_options_sell.is_none()
            && self.stt_futures_sell.is_none()
            && self.exchange_txn_options.is_none()
            && self.exchange_txn_futures.is_none()
            && self.stamp_duty_options_buy.is_none()
            && self.stamp_duty_futures_buy.is_none()
            && self.sebi_fee.is_none()
            && self.gst.is_none()
    }
}

/// Applies overrides on top of a schedule config.
pub fn apply_overrides(base: &CostConfig, o: &CostOverrides) -> CostConfig {
    let mut c = *base;
    if let Some(v) = o.brokerage_per_order {
        c.brokerage_per_order = v;
    }
    if let Some(v) = o.stt_options_sell {
        c.stt_options_sell = v;
    }
    if let Some(v) = o.stt_futures_sell {
        c.stt_futures_sell = v;
    }
    if let Some(v) = o.exchange_txn_options {
        c.exchange_txn_options = v;
    }
    if let Some(v) = o.exchange_txn_futures {
        c.exchange_txn_futures = v;
    }
    if let Some(v) = o.stamp_duty_options_buy {
        c.stamp_duty_options_buy = v;
    }
    if let Some(v) = o.stamp_duty_futures_buy {
        c.stamp_duty_futures_buy = v;
    }
    if let Some(v) = o.sebi_fee {
        c.sebi_fee = v;
    }
    if let Some(v) = o.gst {
        c.gst = v;
    }
    c
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Serialize)]
pub struct CostBreakdown {
    pub brokerage: f64,
    pub stt: f64,
    pub exchange_txn: f64,
    pub stamp_duty: f64,
    pub sebi_fee: f64,
    pub gst: f64,
}

impl CostBreakdown {
    pub fn total(&self) -> f64 {
        self.brokerage + self.stt + self.exchange_txn + self.stamp_duty + self.sebi_fee + self.gst
    }

    pub fn add(&mut self, other: &CostBreakdown) {
        self.brokerage += other.brokerage;
        self.stt += other.stt;
        self.exchange_txn += other.exchange_txn;
        self.stamp_duty += other.stamp_duty;
        self.sebi_fee += other.sebi_fee;
        self.gst += other.gst;
    }
}

/// Cost of a single executed leg.
///
/// `turnover` is premium × quantity for options and price × quantity for futures.
pub fn leg_cost(cfg: &CostConfig, segment: Segment, side: Side, turnover: f64) -> CostBreakdown {
    let turnover = turnover.max(0.0);
    let brokerage = cfg.brokerage_per_order;
    let (stt, exchange_txn, stamp_duty) = match (segment, side) {
        (Segment::Options, Side::Sell) => (
            turnover * cfg.stt_options_sell,
            turnover * cfg.exchange_txn_options,
            0.0,
        ),
        (Segment::Options, Side::Buy) => (
            0.0,
            turnover * cfg.exchange_txn_options,
            turnover * cfg.stamp_duty_options_buy,
        ),
        (Segment::Futures, Side::Sell) => (
            turnover * cfg.stt_futures_sell,
            turnover * cfg.exchange_txn_futures,
            0.0,
        ),
        (Segment::Futures, Side::Buy) => (
            0.0,
            turnover * cfg.exchange_txn_futures,
            turnover * cfg.stamp_duty_futures_buy,
        ),
    };
    let sebi_fee = turnover * cfg.sebi_fee;
    let gst = cfg.gst * (brokerage + exchange_txn + sebi_fee);
    CostBreakdown {
        brokerage,
        stt,
        exchange_txn,
        stamp_duty,
        sebi_fee,
        gst,
    }
}

/// Convenience: round-trip cost for one quantity bought at `entry_price` and sold at `exit_price`.
pub fn round_trip(
    cfg: &CostConfig,
    segment: Segment,
    entry_price: f64,
    exit_price: f64,
    quantity: f64,
) -> CostBreakdown {
    let mut total = leg_cost(cfg, segment, Side::Buy, entry_price * quantity);
    total.add(&leg_cost(cfg, segment, Side::Sell, exit_price * quantity));
    total
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sched(id: &str) -> &'static CostSchedule {
        find_schedule(id).unwrap_or_else(|| panic!("missing schedule {id}"))
    }

    #[test]
    fn schedules_are_sorted_and_well_formed() {
        // Schedules are grouped by market and ascend by effective date inside each.
        for w in COST_SCHEDULES.windows(2) {
            if w[0].market == w[1].market {
                assert!(
                    w[0].effective_from_ts < w[1].effective_from_ts,
                    "schedules must ascend within a market"
                );
            }
            assert_ne!(w[0].id, w[1].id);
        }
        for (i, schedule) in COST_SCHEDULES.iter().enumerate() {
            for j in (i + 2)..COST_SCHEDULES.len() {
                assert!(
                    !(schedule.market == COST_SCHEDULES[j].market
                        && COST_SCHEDULES[j - 1].market != schedule.market),
                    "a market's schedules must be contiguous"
                );
            }
        }
        for s in &COST_SCHEDULES {
            assert!(s.effective_from_ts > 0);
            assert_eq!(find_schedule(s.id).map(|x| x.id), Some(s.id));
            assert_eq!(CostMarket::parse(s.market.as_str()), Some(s.market));
            let c = &s.config;
            assert!(c.brokerage_per_order >= 0.0);
            if s.market == CostMarket::McxAgri {
                // CTT is exempt on agri commodities.
                assert_eq!(c.stt_options_sell, 0.0);
                assert_eq!(c.stt_futures_sell, 0.0);
            } else {
                assert!(c.stt_options_sell > 0.0 && c.stt_futures_sell > 0.0);
            }
            assert!(c.exchange_txn_options > 0.0 && c.exchange_txn_futures > 0.0);
            assert!(c.stamp_duty_options_buy > 0.0 && c.stamp_duty_futures_buy > 0.0);
            assert!(c.sebi_fee > 0.0 && c.gst > 0.0);
        }
        assert_eq!(CostConfig::default(), sched("nse-fno-2026-04").config);
        assert!(find_schedule("nse-fno-1999-01").is_none());
        assert!(find_schedule("mcx-com-1999-01").is_none());
    }

    #[test]
    fn mcx_schedules_are_market_scoped() {
        let apr26 = sched("nse-fno-2026-04").effective_from_ts;
        assert_eq!(
            schedule_for(CostMarket::EquityFno, apr26).id,
            "nse-fno-2026-04"
        );
        assert_eq!(
            schedule_for(CostMarket::McxNonAgri, apr26).id,
            "mcx-com-2026-04"
        );
        assert_eq!(
            schedule_for(CostMarket::McxAgri, apr26).id,
            "mcx-com-agri-2026-04"
        );
        // Before the first MCX schedule the earliest MCX schedule is returned.
        assert_eq!(
            schedule_for(CostMarket::McxNonAgri, 0).id,
            "mcx-com-2026-04"
        );
        assert_eq!(
            schedule_for(CostMarket::McxAgri, 0).id,
            "mcx-com-agri-2026-04"
        );
        assert_eq!(
            earliest_schedule(CostMarket::McxNonAgri).id,
            "mcx-com-2026-04"
        );
        assert_eq!(
            earliest_schedule(CostMarket::McxAgri).id,
            "mcx-com-agri-2026-04"
        );
        // Legacy equity lookup ignores MCX schedules and stays on the NSE chain.
        assert_eq!(schedule_for_ts(apr26).id, "nse-fno-2026-04");
        assert_eq!(
            schedule_for_ts(apr26 + 10 * 365 * 86_400).id,
            "nse-fno-2026-04"
        );
        assert!(CostMarket::McxNonAgri.is_commodity() && CostMarket::McxAgri.is_commodity());
        assert!(!CostMarket::EquityFno.is_commodity());
        assert_eq!(CostMarket::parse("bogus"), None);
    }

    #[test]
    fn mcx_non_agri_futures_and_options_match_published_rates() {
        // One CRUDEOIL lot = 100 bbl; buy @₹6,000 (₹6,00,000), sell @₹6,100 (₹6,10,000).
        let cfg = sched("mcx-com-2026-04").config;
        let buy = leg_cost(&cfg, Segment::Futures, Side::Buy, 6_000.0 * 100.0);
        assert!((buy.brokerage - 20.0).abs() < 1e-12);
        assert_eq!(buy.stt, 0.0); // CTT is sell-side only
        assert!((buy.exchange_txn - 12.6).abs() < 1e-9); // 0.0021%
        assert!((buy.stamp_duty - 12.0).abs() < 1e-9); // 0.002%
        assert!((buy.sebi_fee - 0.6).abs() < 1e-12); // ₹10/crore
        assert!((buy.gst - 5.976).abs() < 1e-9); // 18% × (20 + 12.60 + 0.60)
        assert!((buy.total() - 51.176).abs() < 1e-9);

        let sell = leg_cost(&cfg, Segment::Futures, Side::Sell, 6_100.0 * 100.0);
        assert!((sell.stt - 61.0).abs() < 1e-9); // CTT 0.01% of 6,10,000
        assert_eq!(sell.stamp_duty, 0.0);
        assert!((sell.exchange_txn - 12.81).abs() < 1e-9); // 0.0021%
        assert!((sell.sebi_fee - 0.61).abs() < 1e-12);
        assert!((sell.gst - 6.0156).abs() < 1e-9);
        assert!((sell.total() - 100.4356).abs() < 1e-9);
        assert!(
            (round_trip(&cfg, Segment::Futures, 6_000.0, 6_100.0, 100.0).total() - 151.6116).abs()
                < 1e-9
        );

        // Options: premium 50 × 100 = 5,000 buy; 80 × 100 = 8,000 sell.
        let obuy = leg_cost(&cfg, Segment::Options, Side::Buy, 5_000.0);
        assert!((obuy.exchange_txn - 2.09).abs() < 1e-9); // 0.0418%
        assert!((obuy.stamp_duty - 0.15).abs() < 1e-9); // 0.003%
        assert!((obuy.sebi_fee - 0.005).abs() < 1e-12);
        assert!((obuy.gst - 3.9771).abs() < 1e-9);
        assert!((obuy.total() - 26.2221).abs() < 1e-9);
        let osell = leg_cost(&cfg, Segment::Options, Side::Sell, 8_000.0);
        assert!((osell.stt - 4.0).abs() < 1e-9); // CTT 0.05% of premium
        assert!((osell.exchange_txn - 3.344).abs() < 1e-9);
        assert!((osell.sebi_fee - 0.008).abs() < 1e-12);
        assert!((osell.gst - 4.20336).abs() < 1e-9);
        assert!((osell.total() - 31.55536).abs() < 1e-9);
        assert!(
            (round_trip(&cfg, Segment::Options, 50.0, 80.0, 100.0).total() - 57.77746).abs() < 1e-9
        );
    }

    #[test]
    fn mcx_agri_schedule_exempts_ctt_and_lowers_sebi_fee() {
        let cfg = sched("mcx-com-agri-2026-04").config;
        let buy = leg_cost(&cfg, Segment::Futures, Side::Buy, 6_000.0 * 100.0);
        assert_eq!(buy.stt, 0.0);
        assert!((buy.exchange_txn - 12.6).abs() < 1e-9);
        assert!((buy.stamp_duty - 12.0).abs() < 1e-9);
        assert!((buy.sebi_fee - 0.06).abs() < 1e-12); // ₹1/crore
        assert!((buy.gst - 5.8788).abs() < 1e-9); // 18% × (20 + 12.60 + 0.06)
        assert!((buy.total() - 50.5388).abs() < 1e-9);

        let sell = leg_cost(&cfg, Segment::Futures, Side::Sell, 6_100.0 * 100.0);
        assert_eq!(sell.stt, 0.0); // CTT exempt
        assert!((sell.exchange_txn - 12.81).abs() < 1e-9);
        assert!((sell.sebi_fee - 0.061).abs() < 1e-12);
        assert!((sell.gst - 5.91678).abs() < 1e-9);
        assert!((sell.total() - 38.78778).abs() < 1e-9);

        let osell = leg_cost(&cfg, Segment::Options, Side::Sell, 8_000.0);
        assert_eq!(osell.stt, 0.0);
        assert!((osell.exchange_txn - 3.344).abs() < 1e-9);
        assert!(
            (round_trip(&cfg, Segment::Futures, 6_000.0, 6_100.0, 100.0).total() - 89.32658).abs()
                < 1e-9
        );
    }

    #[test]
    fn schedule_lookup_respects_ist_midnight_boundaries() {
        let oct24 = sched("nse-fno-2024-10").effective_from_ts;
        let mar26 = sched("nse-fno-2026-03").effective_from_ts;
        let apr26 = sched("nse-fno-2026-04").effective_from_ts;
        let apr23 = sched("nse-fno-2023-04").effective_from_ts;

        assert_eq!(schedule_for_ts(0).id, "nse-fno-2023-04");
        assert_eq!(schedule_for_ts(apr23 - 1).id, "nse-fno-2023-04");
        assert_eq!(schedule_for_ts(apr23).id, "nse-fno-2023-04");
        assert_eq!(schedule_for_ts(oct24 - 1).id, "nse-fno-2023-04");
        assert_eq!(schedule_for_ts(oct24).id, "nse-fno-2024-10");
        assert_eq!(schedule_for_ts(mar26 - 1).id, "nse-fno-2024-10");
        assert_eq!(schedule_for_ts(mar26).id, "nse-fno-2026-03");
        assert_eq!(schedule_for_ts(apr26 - 1).id, "nse-fno-2026-03");
        assert_eq!(schedule_for_ts(apr26).id, "nse-fno-2026-04");
        assert_eq!(
            schedule_for_ts(apr26 + 10 * 365 * 86_400).id,
            "nse-fno-2026-04"
        );
    }

    #[test]
    fn options_round_trip_current_schedule() {
        // `nse-fno-2026-04`: STT 0.15% of premium, txn 0.03553%, stamp 0.003%.
        let cfg = CostConfig::default();
        // Buy 75 qty at ₹150, sell at ₹200: buy turnover 11,250; sell turnover 15,000.
        let buy = leg_cost(&cfg, Segment::Options, Side::Buy, 150.0 * 75.0);
        assert!((buy.brokerage - 20.0).abs() < 1e-12);
        assert_eq!(buy.stt, 0.0);
        assert!((buy.exchange_txn - 3.997125).abs() < 1e-9);
        assert!((buy.stamp_duty - 0.3375).abs() < 1e-12);
        assert!((buy.sebi_fee - 0.01125).abs() < 1e-12);
        assert!((buy.gst - 4.3215075).abs() < 1e-9);
        assert!((buy.total() - 28.6673825).abs() < 1e-9);

        let sell = leg_cost(&cfg, Segment::Options, Side::Sell, 200.0 * 75.0);
        assert!((sell.stt - 22.5).abs() < 1e-12);
        assert_eq!(sell.stamp_duty, 0.0);
        assert!((sell.exchange_txn - 5.3295).abs() < 1e-9);
        assert!((sell.sebi_fee - 0.015).abs() < 1e-12);
        assert!((sell.gst - 4.56201).abs() < 1e-9);
        assert!((sell.total() - 52.40651).abs() < 1e-9);

        let rt = round_trip(&cfg, Segment::Options, 150.0, 200.0, 75.0);
        assert!((rt.total() - 81.0738925).abs() < 1e-9);
    }

    #[test]
    fn oct_2024_schedule_matches_published_rates() {
        let cfg = sched("nse-fno-2024-10").config;
        let rt = round_trip(&cfg, Segment::Options, 150.0, 200.0, 75.0);
        assert!((rt.total() - 73.4190175).abs() < 1e-9);
        let buy = leg_cost(&cfg, Segment::Futures, Side::Buy, 23_500.0 * 75.0);
        assert!((buy.exchange_txn - 30.49125).abs() < 1e-9); // 0.00173%
        assert!((buy.stamp_duty - 35.25).abs() < 1e-9); // 0.002%
        let sell = leg_cost(&cfg, Segment::Futures, Side::Sell, 23_600.0 * 75.0);
        assert!((sell.stt - 354.0).abs() < 1e-9); // 0.02%
        assert_eq!(sell.stamp_duty, 0.0);
    }

    #[test]
    fn march_2026_schedule_keeps_stt_and_raises_exchange_charge() {
        let cfg = sched("nse-fno-2026-03").config;
        assert_eq!(cfg.stt_options_sell, 0.001);
        assert_eq!(cfg.stt_futures_sell, 0.0002);
        let sell = leg_cost(&cfg, Segment::Options, Side::Sell, 15_000.0);
        assert!((sell.stt - 15.0).abs() < 1e-12); // 0.1% of premium
        assert!((sell.exchange_txn - 5.3295).abs() < 1e-9); // 0.03553%
        let buy = leg_cost(&cfg, Segment::Futures, Side::Buy, 23_500.0 * 75.0);
        assert!((buy.exchange_txn - 32.25375).abs() < 1e-9); // 0.00183%
    }

    #[test]
    fn april_2023_schedule_matches_pre_oct_2024_rates() {
        let cfg = sched("nse-fno-2023-04").config;
        let sell = leg_cost(&cfg, Segment::Options, Side::Sell, 10_000.0);
        assert!((sell.stt - 5.0).abs() < 1e-12); // 0.05%
        assert!((sell.exchange_txn - 5.0).abs() < 1e-12); // 0.05%
        let fut_sell = leg_cost(&cfg, Segment::Futures, Side::Sell, 1_000_000.0);
        assert!((fut_sell.stt - 100.0).abs() < 1e-9); // 0.01%
        assert!((fut_sell.exchange_txn - 19.0).abs() < 1e-9); // 0.0019%
    }

    #[test]
    fn futures_legs_current_schedule() {
        let cfg = CostConfig::default();
        // One NIFTY futures lot: 75 × 23,500 = ₹17,62,500 notional.
        let buy = leg_cost(&cfg, Segment::Futures, Side::Buy, 23_500.0 * 75.0);
        assert!((buy.stamp_duty - 35.25).abs() < 1e-9); // 0.002% of 17,62,500
        assert_eq!(buy.stt, 0.0);
        assert!((buy.exchange_txn - 32.25375).abs() < 1e-9); // 0.00183%
        let sell = leg_cost(&cfg, Segment::Futures, Side::Sell, 23_600.0 * 75.0);
        assert!((sell.stt - 885.0).abs() < 1e-9); // 0.05% of 17,70,000
        assert_eq!(sell.stamp_duty, 0.0);
    }

    #[test]
    fn overrides_replace_selected_fields_only() {
        let base = sched("nse-fno-2026-04").config;
        let o = CostOverrides {
            brokerage_per_order: Some(0.0),
            gst: Some(0.0),
            ..CostOverrides::default()
        };
        assert!(!o.is_empty());
        let c = apply_overrides(&base, &o);
        assert_eq!(c.brokerage_per_order, 0.0);
        assert_eq!(c.gst, 0.0);
        assert_eq!(c.stt_futures_sell, base.stt_futures_sell);
        assert_eq!(c.exchange_txn_options, base.exchange_txn_options);
        let leg = leg_cost(&c, Segment::Futures, Side::Buy, 1_000_000.0);
        assert_eq!(leg.brokerage, 0.0);
        assert_eq!(leg.gst, 0.0);
        assert!((leg.stamp_duty - 20.0).abs() < 1e-9);
        assert!(CostOverrides::default().is_empty());
        assert!(apply_overrides(&base, &CostOverrides::default()) == base);
    }

    #[test]
    fn zero_turnover_only_brokerage_and_gst() {
        let cfg = CostConfig::default();
        let c = leg_cost(&cfg, Segment::Options, Side::Buy, 0.0);
        assert!((c.brokerage - 20.0).abs() < 1e-12);
        assert!((c.gst - 3.6).abs() < 1e-12);
        assert!((c.total() - 23.6).abs() < 1e-12);
    }
}
