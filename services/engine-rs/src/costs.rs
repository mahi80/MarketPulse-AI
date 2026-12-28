//! Indian F&O cost model.
//!
//! Defaults reflect commonly published NSE F&O rates (including the October 2024
//! STT increase) and are intended to be **verified against current exchange,
//! SEBI and broker schedules** before production use. All rates are fractions
//! (0.001 = 0.1%). Every component is kept configurable and every calculation
//! returns an itemised breakdown so reports can explain the total.

/// Derivatives segment being traded.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Segment {
    /// Options: `turnover` is premium × quantity.
    Options,
    /// Futures: `turnover` is price × lot quantity.
    Futures,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Side {
    Buy,
    Sell,
}

/// Configurable charge schedule. Defaults are NSE F&O values (verify before live use).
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
        Self {
            brokerage_per_order: 20.0,
            stt_options_sell: 0.001,      // 0.1% of premium, sell side
            stt_futures_sell: 0.0002,     // 0.02% of notional, sell side
            exchange_txn_options: 0.0003503, // 0.03503% of premium (NSE options)
            exchange_txn_futures: 0.0000173, // 0.00173% of notional (NSE futures)
            stamp_duty_options_buy: 0.00003, // 0.003% of premium, buy side
            stamp_duty_futures_buy: 0.00002, // 0.002% of notional, buy side
            sebi_fee: 0.000001,           // 0.0001% of turnover
            gst: 0.18,
        }
    }
}

#[derive(Debug, Clone, Copy, Default, PartialEq)]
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

    #[test]
    fn options_round_trip_nifty_example() {
        let cfg = CostConfig::default();
        // Buy 75 qty at ₹150, sell at ₹200: buy turnover 11,250; sell turnover 15,000.
        let buy = leg_cost(&cfg, Segment::Options, Side::Buy, 150.0 * 75.0);
        assert!((buy.brokerage - 20.0).abs() < 1e-12);
        assert_eq!(buy.stt, 0.0);
        assert!((buy.exchange_txn - 3.940875).abs() < 1e-9);
        assert!((buy.stamp_duty - 0.3375).abs() < 1e-12);
        assert!((buy.sebi_fee - 0.01125).abs() < 1e-12);
        assert!((buy.gst - 4.3113825).abs() < 1e-9);
        assert!((buy.total() - 28.6010075).abs() < 1e-9);

        let sell = leg_cost(&cfg, Segment::Options, Side::Sell, 200.0 * 75.0);
        assert!((sell.stt - 15.0).abs() < 1e-12);
        assert_eq!(sell.stamp_duty, 0.0);
        assert!((sell.exchange_txn - 5.2545).abs() < 1e-9);
        assert!((sell.sebi_fee - 0.015).abs() < 1e-12);
        assert!((sell.gst - 4.54851).abs() < 1e-9);
        assert!((sell.total() - 44.81801).abs() < 1e-9);

        let rt = round_trip(&cfg, Segment::Options, 150.0, 200.0, 75.0);
        assert!((rt.total() - 73.4190175).abs() < 1e-9);
    }

    #[test]
    fn futures_legs_use_notional_and_sell_stt() {
        let cfg = CostConfig::default();
        // One NIFTY futures lot: 75 × 23,500 = ₹17,62,500 notional.
        let buy = leg_cost(&cfg, Segment::Futures, Side::Buy, 23_500.0 * 75.0);
        assert!((buy.stamp_duty - 35.25).abs() < 1e-9); // 0.002% of 17,62,500
        assert_eq!(buy.stt, 0.0);
        assert!((buy.exchange_txn - 30.49125).abs() < 1e-9); // 0.00173%
        let sell = leg_cost(&cfg, Segment::Futures, Side::Sell, 23_600.0 * 75.0);
        assert!((sell.stt - 354.0).abs() < 1e-9); // 0.02% of 17,70,000
        assert_eq!(sell.stamp_duty, 0.0);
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
