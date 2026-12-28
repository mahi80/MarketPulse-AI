//! Exchange calendar, session times and expiry rules for Indian markets (IST).
//!
//! Conventions modelled (verify against current NSE/BSE circulars before live use):
//! - Regular session: 09:15–15:30 IST, pre-open from 09:00 IST.
//! - Weekly derivatives expiry: NSE — Tuesday, BSE — Thursday (since September 2025).
//! - If the expiry weekday is a holiday, expiry moves to the previous trading day.
//! - Monthly expiry is the last weekly expiry of the month.
//!
//! The holiday calendar is injected by the caller (Go control plane / data service);
//! this module never fetches external data.

use chrono::{Datelike, Duration, NaiveDate, NaiveDateTime, NaiveTime, Weekday};
use std::collections::BTreeSet;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash)]
pub enum Exchange {
    Nse,
    Bse,
}

impl Exchange {
    /// Weekly derivatives expiry weekday for this exchange.
    pub fn weekly_expiry_weekday(self) -> Weekday {
        match self {
            Exchange::Nse => Weekday::Tue,
            Exchange::Bse => Weekday::Thu,
        }
    }
}

pub const PRE_OPEN_START: NaiveTime = NaiveTime::from_hms_opt(9, 0, 0).unwrap();
pub const SESSION_OPEN: NaiveTime = NaiveTime::from_hms_opt(9, 15, 0).unwrap();
pub const SESSION_CLOSE: NaiveTime = NaiveTime::from_hms_opt(15, 30, 0).unwrap();

/// Trading-day calendar with an explicit holiday set.
#[derive(Debug, Clone, Default)]
pub struct HolidayCalendar {
    holidays: BTreeSet<NaiveDate>,
}

impl HolidayCalendar {
    pub fn new(dates: impl IntoIterator<Item = NaiveDate>) -> Self {
        Self {
            holidays: dates.into_iter().collect(),
        }
    }

    pub fn is_holiday(&self, date: NaiveDate) -> bool {
        self.holidays.contains(&date)
    }

    /// Monday–Friday and not a declared holiday.
    pub fn is_trading_day(&self, date: NaiveDate) -> bool {
        !matches!(date.weekday(), Weekday::Sat | Weekday::Sun) && !self.is_holiday(date)
    }

    /// Expiry date for the week (Mon–Sun) containing `date`: the exchange's weekly
    /// expiry weekday, rolled back to the previous trading day if it falls on a
    /// holiday. Works for any day of the week, including days after the expiry.
    pub fn weekly_expiry_for_week(&self, exchange: Exchange, date: NaiveDate) -> NaiveDate {
        let week_start = date - Duration::days(date.weekday().num_days_from_monday() as i64);
        let target = exchange.weekly_expiry_weekday().num_days_from_monday() as i64;
        let mut d = week_start + Duration::days(target);
        while !self.is_trading_day(d) {
            d -= Duration::days(1);
        }
        d
    }

    pub fn is_weekly_expiry(&self, exchange: Exchange, date: NaiveDate) -> bool {
        self.is_trading_day(date) && self.weekly_expiry_for_week(exchange, date) == date
    }

    /// True when `date` is the last weekly expiry of its calendar month.
    pub fn is_monthly_expiry(&self, exchange: Exchange, date: NaiveDate) -> bool {
        if !self.is_weekly_expiry(exchange, date) {
            return false;
        }
        let next_week = date + Duration::days(7);
        self.weekly_expiry_for_week(exchange, next_week).month() != date.month()
    }

    /// Regular session open check: trading day and 09:15 <= time < 15:30 IST.
    pub fn is_market_open(&self, exchange: Exchange, at: NaiveDateTime) -> bool {
        let _ = exchange; // sessions are common to NSE/BSE cash and F&O today
        self.is_trading_day(at.date()) && at.time() >= SESSION_OPEN && at.time() < SESSION_CLOSE
    }

    /// True when `at` is in the pre-open window [09:00, 09:15) on a trading day.
    pub fn is_pre_open(&self, exchange: Exchange, at: NaiveDateTime) -> bool {
        let _ = exchange;
        self.is_trading_day(at.date()) && at.time() >= PRE_OPEN_START && at.time() < SESSION_OPEN
    }

    /// Minutes elapsed since session open (negative before open, > 375 after close).
    pub fn minutes_since_open(at: NaiveDateTime) -> i64 {
        let open = at.date().and_time(SESSION_OPEN);
        (at - open).num_minutes()
    }

    /// True when `at` is within `n` minutes of the session close.
    pub fn is_near_close(at: NaiveDateTime, window_minutes: i64) -> bool {
        let close = at.date().and_time(SESSION_CLOSE);
        let diff = (close - at).num_minutes();
        (0..=window_minutes).contains(&diff)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn d(y: i32, m: u32, day: u32) -> NaiveDate {
        NaiveDate::from_ymd_opt(y, m, day).unwrap()
    }

    fn dt(y: i32, m: u32, day: u32, h: u32, min: u32) -> NaiveDateTime {
        d(y, m, day).and_hms_opt(h, min, 0).unwrap()
    }

    #[test]
    fn weekdays_are_2026_12_28_monday() {
        assert_eq!(d(2026, 12, 28).weekday(), Weekday::Mon);
        assert_eq!(d(2026, 12, 29).weekday(), Weekday::Tue);
        assert_eq!(d(2026, 12, 31).weekday(), Weekday::Thu);
    }

    #[test]
    fn nse_weekly_expiry_is_tuesday_and_bse_is_thursday() {
        let cal = HolidayCalendar::default();
        assert!(cal.is_weekly_expiry(Exchange::Nse, d(2026, 12, 29)));
        assert!(!cal.is_weekly_expiry(Exchange::Nse, d(2026, 12, 31)));
        assert!(cal.is_weekly_expiry(Exchange::Bse, d(2026, 12, 31)));
        assert!(!cal.is_weekly_expiry(Exchange::Bse, d(2026, 12, 29)));
        // weekends are never trading days
        assert!(!cal.is_weekly_expiry(Exchange::Nse, d(2026, 12, 27)));
    }

    #[test]
    fn weekly_expiry_lookup_is_week_based() {
        let cal = HolidayCalendar::default();
        // Any day in the week Mon 28 Dec – Fri 1 Jan maps to Tue 29 Dec.
        assert_eq!(
            cal.weekly_expiry_for_week(Exchange::Nse, d(2026, 12, 28)),
            d(2026, 12, 29)
        );
        assert_eq!(
            cal.weekly_expiry_for_week(Exchange::Nse, d(2026, 12, 31)),
            d(2026, 12, 29)
        );
        // BSE Thursday.
        assert_eq!(
            cal.weekly_expiry_for_week(Exchange::Bse, d(2026, 12, 28)),
            d(2026, 12, 31)
        );
    }

    #[test]
    fn holiday_rolls_expiry_to_previous_trading_day() {
        let cal = HolidayCalendar::new([d(2026, 12, 29)]);
        assert!(!cal.is_trading_day(d(2026, 12, 29)));
        assert!(cal.is_weekly_expiry(Exchange::Nse, d(2026, 12, 28)));
        assert_eq!(
            cal.weekly_expiry_for_week(Exchange::Nse, d(2026, 12, 29)),
            d(2026, 12, 28)
        );
    }

    #[test]
    fn monthly_expiry_is_last_weekly_expiry_of_month() {
        let cal = HolidayCalendar::default();
        assert!(cal.is_monthly_expiry(Exchange::Nse, d(2026, 12, 29)));
        assert!(!cal.is_monthly_expiry(Exchange::Nse, d(2026, 12, 22)));
    }

    #[test]
    fn session_open_window() {
        let cal = HolidayCalendar::default();
        assert!(!cal.is_market_open(Exchange::Nse, dt(2026, 12, 29, 9, 14)));
        assert!(cal.is_market_open(Exchange::Nse, dt(2026, 12, 29, 9, 15)));
        assert!(cal.is_market_open(Exchange::Nse, dt(2026, 12, 29, 15, 29)));
        assert!(!cal.is_market_open(Exchange::Nse, dt(2026, 12, 29, 15, 30)));
        assert!(cal.is_pre_open(Exchange::Nse, dt(2026, 12, 29, 9, 5)));
        assert!(!cal.is_market_open(Exchange::Nse, dt(2026, 12, 27, 11, 0))); // Sunday
    }

    #[test]
    fn session_minutes_and_near_close() {
        assert_eq!(
            HolidayCalendar::minutes_since_open(dt(2026, 12, 29, 9, 15)),
            0
        );
        assert_eq!(
            HolidayCalendar::minutes_since_open(dt(2026, 12, 29, 10, 15)),
            60
        );
        assert!(HolidayCalendar::is_near_close(dt(2026, 12, 29, 15, 25), 10));
        assert!(!HolidayCalendar::is_near_close(dt(2026, 12, 29, 14, 0), 10));
    }
}
