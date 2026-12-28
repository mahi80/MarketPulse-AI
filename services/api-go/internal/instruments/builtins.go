package instruments

// Built-in seed registry. Lot sizes reflect NSE/BSE index-derivative market lots
// as published for 2026 (Zerodha contract-lot reference, Apr 2026): NIFTY 65,
// BANKNIFTY 30, FINNIFTY 60, MIDCPNIFTY 120, NIFTYNXT50 25, SENSEX 20,
// BANKEX 30, SENSEX50 75. Index/derivative tick size is 0.05; cash-equity tick
// size is 0.01 and market lot is 1.
//
// MCX commodity contracts (Dhan lot-size reference, as of 28 Dec 2026):
// CRUDEOIL 100 BBL, CRUDEOILM 10 BBL, GOLD 1 kg (quoted per 10 g → 100 quote
// units per lot), GOLDM 100 g (10 quote units), SILVER 30 kg, SILVERM 5 kg,
// NATURALGAS 1250 mmBtu, NATGASMINI 250 mmBtu, COPPER 2500 kg, ZINC 5 MT
// (5000 kg). Commodity lot_size is expressed in the contract's price-quote
// units so that price × lot_size is the contract notional. Treat this as
// reference metadata, not a live contract master.

func seedIndex(symbol, name, exchange string, lot int, aliases ...string) Instrument {
	return Instrument{
		Symbol:   symbol,
		Name:     name,
		Exchange: exchange,
		Segment:  SegmentIndex,
		Type:     TypeIndex,
		LotSize:  lot,
		TickSize: defaultDerivTick,
		Currency: CurrencyINR,
		Status:   StatusActive,
		Aliases:  aliases,
		Source:   SourceSeed,
		Builtin:  true,
	}
}

func seedEquity(symbol, name, isin string, aliases ...string) Instrument {
	return Instrument{
		Symbol:   symbol,
		Name:     name,
		Exchange: ExchangeNSE,
		Segment:  SegmentEquity,
		Type:     TypeEquity,
		ISIN:     isin,
		LotSize:  1,
		TickSize: defaultEquityTick,
		Currency: CurrencyINR,
		Status:   StatusActive,
		Aliases:  aliases,
		Source:   SourceSeed,
		Builtin:  true,
	}
}

func seedCommodity(symbol, name string, quoteLot int, tick float64, aliases ...string) Instrument {
	return Instrument{
		Symbol:   symbol,
		Name:     name,
		Exchange: ExchangeMCX,
		Segment:  SegmentCommodity,
		Type:     TypeCommodity,
		LotSize:  quoteLot,
		TickSize: tick,
		Currency: CurrencyINR,
		Status:   StatusActive,
		Aliases:  aliases,
		Source:   SourceSeed,
		Builtin:  true,
	}
}

var builtinList = []Instrument{
	// NSE indices (underlying index of NSE F&O contracts).
	seedIndex("NIFTY", "Nifty 50", ExchangeNSE, 65, "NIFTY 50", "NIFTY50"),
	seedIndex("BANKNIFTY", "Nifty Bank", ExchangeNSE, 30, "BANK NIFTY", "NIFTY BANK"),
	seedIndex("FINNIFTY", "Nifty Financial Services", ExchangeNSE, 60, "NIFTY FIN SERVICE"),
	seedIndex("MIDCPNIFTY", "Nifty Midcap Select", ExchangeNSE, 120, "NIFTY MIDCAP SELECT"),
	seedIndex("NIFTYNXT50", "Nifty Next 50", ExchangeNSE, 25, "NIFTY NEXT 50"),

	// BSE indices.
	seedIndex("SENSEX", "BSE Sensex", ExchangeBSE, 20, "BSE SENSEX", "SENSEX 30"),
	seedIndex("BANKEX", "BSE Bankex", ExchangeBSE, 30, "BSE BANKEX"),
	seedIndex("SENSEX50", "BSE Sensex 50", ExchangeBSE, 75, "BSE SENSEX 50"),

	// Liquid NSE cash equities.
	seedEquity("RELIANCE", "Reliance Industries", "INE002A01018"),
	seedEquity("TCS", "Tata Consultancy Services", "INE467B01029"),
	seedEquity("HDFCBANK", "HDFC Bank", "INE040A01034"),
	seedEquity("ICICIBANK", "ICICI Bank", "INE090A01021"),
	seedEquity("INFY", "Infosys", "INE009A01021"),
	seedEquity("SBIN", "State Bank of India", "INE062A01020"),
	seedEquity("BHARTIARTL", "Bharti Airtel", "INE397D01024"),
	seedEquity("ITC", "ITC", "INE154A01025"),
	seedEquity("LT", "Larsen & Toubro", "INE018A01030"),
	seedEquity("AXISBANK", "Axis Bank", "INE238A01034"),
	seedEquity("HINDUNILVR", "Hindustan Unilever", "INE030A01027"),
	seedEquity("SUNPHARMA", "Sun Pharmaceutical Industries", "INE044A01036"),

	// MCX commodity futures (lot size in price-quote units; tick per quote unit).
	seedCommodity("CRUDEOIL", "Crude Oil Futures (MCX, 100 bbl)", 100, 1, "CRUDE OIL", "CRUDEOIL FUT"),
	seedCommodity("CRUDEOILM", "Crude Oil Mini Futures (MCX, 10 bbl)", 10, 1, "CRUDE OIL MINI", "CRUDEOIL MINI"),
	seedCommodity("GOLD", "Gold Futures (MCX, 1 kg, quoted per 10 g)", 100, 1, "GOLD 1KG", "GOLD FUT"),
	seedCommodity("GOLDM", "Gold Mini Futures (MCX, 100 g, quoted per 10 g)", 10, 1, "GOLD MINI"),
	seedCommodity("SILVER", "Silver Futures (MCX, 30 kg)", 30, 1, "SILVER 30KG"),
	seedCommodity("SILVERM", "Silver Mini Futures (MCX, 5 kg)", 5, 1, "SILVER MINI"),
	seedCommodity("NATURALGAS", "Natural Gas Futures (MCX, 1250 mmBtu)", 1250, 0.1, "NAT GAS", "NATURAL GAS"),
	seedCommodity("NATGASMINI", "Natural Gas Mini Futures (MCX, 250 mmBtu)", 250, 0.1, "NATURAL GAS MINI", "NATGAS MINI"),
	seedCommodity("COPPER", "Copper Futures (MCX, 2500 kg)", 2500, defaultDerivTick, "COPPER FUT"),
	seedCommodity("ZINC", "Zinc Futures (MCX, 5 MT = 5000 kg)", 5000, defaultDerivTick, "ZINC 5MT"),
}

var builtinBySymbol = func() map[string]Instrument {
	m := make(map[string]Instrument, len(builtinList))
	for _, b := range builtinList {
		m[b.Symbol] = b
	}
	return m
}()

// Builtins returns a copy of the built-in seed registry.
func Builtins() []Instrument {
	out := make([]Instrument, len(builtinList))
	copy(out, builtinList)
	return out
}
