package tdx

import "slices"

type CapabilityID string
type CapabilityDomain string
type ExecutionClass string
type RiskClass string
type IntegrationMode string

const (
	DomainLifecycle    CapabilityDomain = "lifecycle"
	DomainMarket       CapabilityDomain = "market_reference"
	DomainAction       CapabilityDomain = "action"
	DomainProfessional CapabilityDomain = "professional"
	DomainSubscription CapabilityDomain = "subscription"
	DomainFormula      CapabilityDomain = "formula"
	DomainAccount      CapabilityDomain = "account_trading"
)

const (
	ExecutionLocal             ExecutionClass = "local"
	ExecutionStatelessRead     ExecutionClass = "stateless_read"
	ExecutionSessionStateful   ExecutionClass = "session_stateful"
	ExecutionInstallationWrite ExecutionClass = "installation_write"
	ExecutionSubscription      ExecutionClass = "subscription"
	ExecutionTrading           ExecutionClass = "trading"
)

const (
	RiskNone        RiskClass = "none"
	RiskRead        RiskClass = "read"
	RiskClientWrite RiskClass = "client_write"
	RiskSensitive   RiskClass = "sensitive_read"
	RiskTrading     RiskClass = "trading"
	RiskSource      RiskClass = "source_send"
)

const (
	IntegrationPure       IntegrationMode = "pure"
	IntegrationReadOnly   IntegrationMode = "real_read_only"
	IntegrationReversible IntegrationMode = "real_reversible"
	IntegrationSafeReject IntegrationMode = "real_safe_reject"
	IntegrationKnownIssue IntegrationMode = "known_vendor_issue"
)

type CapabilityDescriptor struct {
	ID          CapabilityID
	PythonName  string
	GoName      string
	Domain      CapabilityDomain
	Execution   ExecutionClass
	Risk        RiskClass
	Integration IntegrationMode
	DLLExport   string
	VendorType  int
	HasType     bool
	KnownIssue  string
}

const (
	CapabilityInitialize            CapabilityID = "initialize"
	CapabilityClose                 CapabilityID = "close"
	CapabilityPriceDF               CapabilityID = "price_df"
	CapabilityPrintToTDX            CapabilityID = "print_to_tdx"
	CapabilityFilterDictByFields    CapabilityID = "filter_dict_by_fields"
	CapabilityMarketData            CapabilityID = "get_market_data"
	CapabilityDividendFactors       CapabilityID = "get_divid_factors"
	CapabilityStockInfo             CapabilityID = "get_stock_info"
	CapabilityMarketSnapshot        CapabilityID = "get_market_snapshot"
	CapabilitySendMessage           CapabilityID = "send_message"
	CapabilitySendFile              CapabilityID = "send_file"
	CapabilitySendWarning           CapabilityID = "send_warn"
	CapabilitySendBacktestData      CapabilityID = "send_bt_data"
	CapabilitySendUserBlock         CapabilityID = "send_user_block"
	CapabilitySectorList            CapabilityID = "get_sector_list"
	CapabilityUserSector            CapabilityID = "get_user_sector"
	CapabilitySectorMembers         CapabilityID = "get_stock_list_in_sector"
	CapabilityFinancialData         CapabilityID = "get_financial_data"
	CapabilityFinancialDataAt       CapabilityID = "get_financial_data_by_date"
	CapabilityStockMetricHistory    CapabilityID = "get_gpjy_value"
	CapabilityStockMetricsAt        CapabilityID = "get_gpjy_value_by_date"
	CapabilitySectorMetricHistory   CapabilityID = "get_bkjy_value"
	CapabilitySectorMetricsAt       CapabilityID = "get_bkjy_value_by_date"
	CapabilityMarketMetricHistory   CapabilityID = "get_scjy_value"
	CapabilityMarketMetricsAt       CapabilityID = "get_scjy_value_by_date"
	CapabilityStockMetrics          CapabilityID = "get_gp_one_data"
	CapabilityTradingCalendar       CapabilityID = "get_trading_calendar"
	CapabilityTradingDates          CapabilityID = "get_trading_dates"
	CapabilityStockList             CapabilityID = "get_stock_list"
	CapabilitySubscribeQuote        CapabilityID = "subscribe_quote"
	CapabilitySubscribeRealtime     CapabilityID = "subscribe_hq"
	CapabilityUnsubscribeRealtime   CapabilityID = "unsubscribe_hq"
	CapabilitySubscribedInstruments CapabilityID = "get_subscribe_hq_stock_list"
	CapabilityRefreshCache          CapabilityID = "refresh_cache"
	CapabilityRefreshKline          CapabilityID = "refresh_kline"
	CapabilityDownloadFile          CapabilityID = "download_file"
	CapabilityCreateSector          CapabilityID = "create_sector"
	CapabilityDeleteSector          CapabilityID = "delete_sector"
	CapabilityRenameSector          CapabilityID = "rename_sector"
	CapabilityClearSector           CapabilityID = "clear_sector"
	CapabilityConvertibleBondInfo   CapabilityID = "get_kzz_info"
	CapabilityIPOInfo               CapabilityID = "get_ipo_info"
	CapabilityFormulaFormatData     CapabilityID = "formula_format_data"
	CapabilityFormulaSetData        CapabilityID = "formula_set_data"
	CapabilityFormulaSetDataInfo    CapabilityID = "formula_set_data_info"
	CapabilityFormulaData           CapabilityID = "formula_get_data"
	CapabilityRunFormula            CapabilityID = "tdx_formula"
	CapabilityRunIndicator          CapabilityID = "formula_zb"
	CapabilityRunSelector           CapabilityID = "formula_xg"
	CapabilityRunExpert             CapabilityID = "formula_exp"
	CapabilityMoreInfo              CapabilityID = "get_more_info"
	CapabilityShareCapital          CapabilityID = "get_gb_info"
	CapabilityShareCapitalRange     CapabilityID = "get_gb_info_by_date"
	CapabilityRunFormulaBatch       CapabilityID = "formula_process_mul"
	CapabilityRunSelectorBatch      CapabilityID = "formula_process_mul_xg"
	CapabilityRunIndicatorBatch     CapabilityID = "formula_process_mul_zb"
	CapabilityRunExpertBatch        CapabilityID = "formula_process_mul_exp"
	CapabilityTrackingETFs          CapabilityID = "get_trackzs_etf_info"
	CapabilityStockAccount          CapabilityID = "stock_account"
	CapabilityStockAsset            CapabilityID = "query_stock_asset"
	CapabilityStockOrders           CapabilityID = "query_stock_orders"
	CapabilityStockPositions        CapabilityID = "query_stock_positions"
	CapabilityOrderStock            CapabilityID = "order_stock"
	CapabilityCancelStockOrder      CapabilityID = "cancel_order_stock"
	CapabilityRelations             CapabilityID = "get_relation"
	CapabilityExecuteTDX            CapabilityID = "exec_to_tdx"
	CapabilityPriceVolume           CapabilityID = "get_pricevol"
	CapabilityFormulaList           CapabilityID = "formula_get_all"
	CapabilityFormulaInfo           CapabilityID = "formula_get_info"
	CapabilitySearchInstruments     CapabilityID = "get_match_stkinfo"
	CapabilityExDayData             CapabilityID = "get_exday_data"
	CapabilityLimitData             CapabilityID = "get_zdt_data"
	CapabilitySendSource            CapabilityID = "send_source"
)

func descriptor(id CapabilityID, goName string, domain CapabilityDomain, execution ExecutionClass, risk RiskClass, integration IntegrationMode, export string, vendorType int, hasType bool, knownIssue string) CapabilityDescriptor {
	return CapabilityDescriptor{ID: id, PythonName: string(id), GoName: goName, Domain: domain, Execution: execution, Risk: risk, Integration: integration, DLLExport: export, VendorType: vendorType, HasType: hasType, KnownIssue: knownIssue}
}

var capabilityCatalog = []CapabilityDescriptor{
	descriptor(CapabilityInitialize, "Open", DomainLifecycle, ExecutionLocal, RiskNone, IntegrationReadOnly, "InitConnect", 0, false, ""),
	descriptor(CapabilityClose, "Client.Close", DomainLifecycle, ExecutionLocal, RiskNone, IntegrationReadOnly, "CloseConnect", 0, false, ""),
	descriptor(CapabilityPriceDF, "NormalizeSeries", DomainLifecycle, ExecutionLocal, RiskNone, IntegrationPure, "", 0, false, ""),
	descriptor(CapabilityPrintToTDX, "Client.ExportTables", DomainLifecycle, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "", 0, false, ""),
	descriptor(CapabilityFilterDictByFields, "SelectFields", DomainLifecycle, ExecutionLocal, RiskNone, IntegrationPure, "", 0, false, ""),
	descriptor(CapabilityMarketData, "Client.MarketData", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 1, true, ""),
	descriptor(CapabilityDividendFactors, "Client.DividendFactors", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 4, true, ""),
	descriptor(CapabilityStockInfo, "Client.StockInfo", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 2, true, ""),
	descriptor(CapabilityMarketSnapshot, "Client.MarketSnapshot", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 3, true, ""),
	descriptor(CapabilitySendMessage, "Client.SendMessage", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "SetMsgToMain", 2, true, ""),
	descriptor(CapabilitySendFile, "Client.SendFile", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "SetMsgToMain", 3, true, ""),
	descriptor(CapabilitySendWarning, "Client.SendWarning", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "SetMsgToMain", 4, true, ""),
	descriptor(CapabilitySendBacktestData, "Client.SendBacktestData", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "SetMsgToMain", 5, true, ""),
	descriptor(CapabilitySendUserBlock, "Client.UpdateUserSector", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "SetMsgToMain", 1, true, ""),
	descriptor(CapabilitySectorList, "Client.Sectors", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 5, true, ""),
	descriptor(CapabilityUserSector, "Client.UserSectors", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 19, true, ""),
	descriptor(CapabilitySectorMembers, "Client.SectorMembers", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 6, true, ""),
	descriptor(CapabilityFinancialData, "Client.FinancialHistory", DomainProfessional, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetProDataInStr", 1, true, ""),
	descriptor(CapabilityFinancialDataAt, "Client.FinancialAt", DomainProfessional, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetProDataInStr", 2, true, ""),
	descriptor(CapabilityStockMetricHistory, "Client.StockMetricHistory", DomainProfessional, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetProDataInStr", 3, true, ""),
	descriptor(CapabilityStockMetricsAt, "Client.StockMetricsAt", DomainProfessional, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetProDataInStr", 4, true, ""),
	descriptor(CapabilitySectorMetricHistory, "Client.SectorMetricHistory", DomainProfessional, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetProDataInStr", 5, true, ""),
	descriptor(CapabilitySectorMetricsAt, "Client.SectorMetricsAt", DomainProfessional, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetProDataInStr", 6, true, ""),
	descriptor(CapabilityMarketMetricHistory, "Client.MarketMetricHistory", DomainProfessional, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetProDataInStr", 7, true, ""),
	descriptor(CapabilityMarketMetricsAt, "Client.MarketMetricsAt", DomainProfessional, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetProDataInStr", 8, true, ""),
	descriptor(CapabilityStockMetrics, "Client.StockMetrics", DomainProfessional, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetProDataInStr", 9, true, ""),
	descriptor(CapabilityTradingCalendar, "Client.TradingCalendar", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 12, true, "known historical gaps in the installed supplier calendar"),
	descriptor(CapabilityTradingDates, "Client.TradingDates", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 12, true, "known historical gaps in the installed supplier calendar"),
	descriptor(CapabilityStockList, "Client.Instruments", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 0, true, ""),
	descriptor(CapabilitySubscribeQuote, "Client.SubscribeQuote", DomainSubscription, ExecutionSubscription, RiskRead, IntegrationKnownIssue, "SubscribeGPData", 0, false, "current tqcenter implementation references undefined request variables"),
	descriptor(CapabilitySubscribeRealtime, "Client.SubscribeRealtime", DomainSubscription, ExecutionSubscription, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 102, true, ""),
	descriptor(CapabilityUnsubscribeRealtime, "Subscription.Close", DomainSubscription, ExecutionSubscription, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 102, true, ""),
	descriptor(CapabilitySubscribedInstruments, "Subscription.Instruments", DomainSubscription, ExecutionLocal, RiskRead, IntegrationPure, "", 0, false, ""),
	descriptor(CapabilityRefreshCache, "Client.RefreshCache", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "GetTdxDataStr", 16, true, ""),
	descriptor(CapabilityRefreshKline, "Client.RefreshKline", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "GetTdxDataStr", 17, true, ""),
	descriptor(CapabilityDownloadFile, "Client.DownloadFile", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "GetTdxDataStr", 18, true, ""),
	descriptor(CapabilityCreateSector, "Client.CreateSector", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "SetMsgToMain", 11, true, ""),
	descriptor(CapabilityDeleteSector, "Client.DeleteSector", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "SetMsgToMain", 12, true, ""),
	descriptor(CapabilityRenameSector, "Client.RenameSector", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "SetMsgToMain", 13, true, ""),
	descriptor(CapabilityClearSector, "Client.ClearSector", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationReversible, "SetMsgToMain", 14, true, ""),
	descriptor(CapabilityConvertibleBondInfo, "Client.ConvertibleBondInfo", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 8, true, ""),
	descriptor(CapabilityIPOInfo, "Client.IPOInfo", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 9, true, ""),
	descriptor(CapabilityFormulaFormatData, "FormatFormulaData", DomainFormula, ExecutionLocal, RiskNone, IntegrationPure, "", 0, false, ""),
	descriptor(CapabilityFormulaSetData, "Session.FormulaSetData", DomainFormula, ExecutionSessionStateful, RiskRead, IntegrationReadOnly, "TdxFuncMain", 0, true, ""),
	descriptor(CapabilityFormulaSetDataInfo, "Session.FormulaSetDataInfo", DomainFormula, ExecutionSessionStateful, RiskRead, IntegrationReadOnly, "TdxFuncMain", 1, true, ""),
	descriptor(CapabilityFormulaData, "Session.FormulaData", DomainFormula, ExecutionSessionStateful, RiskRead, IntegrationReadOnly, "TdxFuncMain", 2, true, ""),
	descriptor(CapabilityRunFormula, "Session.RunFormula", DomainFormula, ExecutionSessionStateful, RiskRead, IntegrationReadOnly, "TdxFuncMain", 3, true, ""),
	descriptor(CapabilityRunIndicator, "Session.RunIndicator", DomainFormula, ExecutionSessionStateful, RiskRead, IntegrationReadOnly, "TdxFuncMain", 3, true, ""),
	descriptor(CapabilityRunSelector, "Session.RunSelector", DomainFormula, ExecutionSessionStateful, RiskRead, IntegrationReadOnly, "TdxFuncMain", 3, true, ""),
	descriptor(CapabilityRunExpert, "Session.RunExpert", DomainFormula, ExecutionSessionStateful, RiskRead, IntegrationReadOnly, "TdxFuncMain", 3, true, ""),
	descriptor(CapabilityMoreInfo, "Client.MoreInfo", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 20, true, ""),
	descriptor(CapabilityShareCapital, "Client.ShareCapital", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 21, true, ""),
	descriptor(CapabilityShareCapitalRange, "Client.ShareCapitalRange", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 21, true, "reconstructed history has no announcement/version provenance"),
	descriptor(CapabilityRunFormulaBatch, "Client.RunFormulaBatch", DomainFormula, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "TdxFuncMain", 4, true, ""),
	descriptor(CapabilityRunSelectorBatch, "Client.RunSelectorBatch", DomainFormula, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "TdxFuncMain", 4, true, ""),
	descriptor(CapabilityRunIndicatorBatch, "Client.RunIndicatorBatch", DomainFormula, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "TdxFuncMain", 4, true, ""),
	descriptor(CapabilityRunExpertBatch, "Client.RunExpertBatch", DomainFormula, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "TdxFuncMain", 4, true, ""),
	descriptor(CapabilityTrackingETFs, "Client.TrackingETFs", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 22, true, ""),
	descriptor(CapabilityStockAccount, "Client.OpenStockAccount", DomainAccount, ExecutionSessionStateful, RiskSensitive, IntegrationReadOnly, "GetOrderStr", 0, true, ""),
	descriptor(CapabilityStockAsset, "Account.Asset", DomainAccount, ExecutionSessionStateful, RiskSensitive, IntegrationReadOnly, "GetOrderStr", 1, true, ""),
	descriptor(CapabilityStockOrders, "Account.Orders", DomainAccount, ExecutionSessionStateful, RiskSensitive, IntegrationReadOnly, "GetOrderStr", 2, true, ""),
	descriptor(CapabilityStockPositions, "Account.Positions", DomainAccount, ExecutionSessionStateful, RiskSensitive, IntegrationReadOnly, "GetOrderStr", 3, true, ""),
	descriptor(CapabilityOrderStock, "Account.PlaceOrder", DomainAccount, ExecutionTrading, RiskTrading, IntegrationSafeReject, "GetOrderStr", 4, true, ""),
	descriptor(CapabilityCancelStockOrder, "Account.CancelOrder", DomainAccount, ExecutionTrading, RiskTrading, IntegrationSafeReject, "GetOrderStr", 5, true, ""),
	descriptor(CapabilityRelations, "Client.InstrumentRelations", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 23, true, ""),
	descriptor(CapabilityExecuteTDX, "Client.ExecuteTDX", DomainAction, ExecutionInstallationWrite, RiskClientWrite, IntegrationSafeReject, "SetMsgToMain", 15, true, ""),
	descriptor(CapabilityPriceVolume, "Client.PriceVolume", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 24, true, ""),
	descriptor(CapabilityFormulaList, "Client.Formulas", DomainFormula, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "TdxFuncMain", 5, true, ""),
	descriptor(CapabilityFormulaInfo, "Client.FormulaInfo", DomainFormula, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "TdxFuncMain", 6, true, ""),
	descriptor(CapabilitySearchInstruments, "Client.SearchInstruments", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 7, true, ""),
	descriptor(CapabilityExDayData, "Client.ExDayData", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationReadOnly, "GetTdxDataStr", 25, true, ""),
	descriptor(CapabilityLimitData, "Client.LimitData", DomainMarket, ExecutionStatelessRead, RiskRead, IntegrationKnownIssue, "GetTdxDataStr", 26, true, "current supplier response contains incorrect instrument codes and zero values"),
	descriptor(CapabilitySendSource, "Client.SendSource", DomainAction, ExecutionInstallationWrite, RiskSource, IntegrationSafeReject, "SetMsgToMain", 16, true, ""),
}

func CapabilityCatalog() []CapabilityDescriptor {
	return slices.Clone(capabilityCatalog)
}

func Capability(id CapabilityID) (CapabilityDescriptor, bool) {
	for _, capability := range capabilityCatalog {
		if capability.ID == id {
			return capability, true
		}
	}
	return CapabilityDescriptor{}, false
}
