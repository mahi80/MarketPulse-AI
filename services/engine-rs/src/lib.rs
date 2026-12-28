//! MarketPulse deterministic compute engine.
//!
//! Owned by the Rust compute plane (see `architecture/TECHNICAL_BLUEPRINT.md` §4).
//! Every module here is deterministic given inputs and version:
//!
//! - [`calendar`]: Indian exchange calendar, sessions and weekly/monthly expiry rules (IST).
//! - [`indicators`]: technical indicators with golden-tested definitions.
//! - [`greeks`]: Black-Scholes-Merton pricing, Greeks and implied volatility.
//! - [`costs`]: Indian F&O cost model (STT, exchange charges, stamp duty, SEBI fee, GST, brokerage).
//! - [`backtest`]: event-driven bar backtester that executes signals at the next bar open.
//! - [`regime`]: deterministic market-regime classifier (Adaptive Regime Engine Phase 1).
//! - [`walkforward`]: rolling out-of-sample validation harness (slow-loop foundation).
//! - [`payoff`]: options payoff, breakevens, max profit/loss, BSM Greeks and scenario stress.

pub mod backtest;
pub mod calendar;
pub mod costs;
pub mod greeks;
pub mod indicators;
pub mod payoff;
pub mod regime;
pub mod walkforward;
