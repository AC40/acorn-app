import SwiftUI
import Charts

/// Tokens and money used by every bot, and how much of each plan is left:
/// one card per signed-in agent or API key, then a report for a time range.
public struct UsageView: View {
    @Environment(AcornStore.self) private var store
    @AppStorage("usage.range") private var range = UsageRange.week
    @State private var report: UsageReport?
    @State private var reportError: AcornError?
    @State private var limitsError: AcornError?
    @State private var loading = false
    @State private var refreshing = false

    public init() {}

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                PageHeader(String(localized: "Usage"), String(localized: "Tokens and money your bots used, and how much of each plan is left.")) { refreshButton }
                plans
                SpendingLimitsGroup()
                rangePicker
                reportSection
            }
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.vertical, PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity, alignment: Alignment(horizontal: PageMetrics.side, vertical: .center))
        }
        .background(AcornColor.page)
        .task { await loadLimits(force: false) }
        .task(id: "\(range.rawValue) \(store.usageTick)") { await loadReport() }
        .refreshable { await reload() }
        .navigationTitle("Usage")
        #if os(iOS)
        .toolbar {
            ToolbarItem(placement: .primaryAction) { refreshButton }
        }
        #endif
    }

    // MARK: Loading

    private func loadLimits(force: Bool) async {
        do {
            try await store.loadUsageLimits(force: force)
            limitsError = nil
        } catch {
            if Task.isCancelled { return }
            limitsError = AcornError.from(error)
        }
    }

    private func loadReport() async {
        let asked = range, isShown = report?.range == asked.rawValue
        if !isShown { loading = true }
        do {
            let next = try await store.api.usage(range: asked)
            // Another time was picked meanwhile, and its own answer is on the way.
            guard !Task.isCancelled, asked == range else { return }
            loading = false
            withAnimation(Motion.standard) {
                report = next
                reportError = nil
            }
        } catch {
            guard !Task.isCancelled, asked == range else { return }
            loading = false
            // A report of this time that is there already stays.
            if !isShown { reportError = AcornError.from(error) }
        }
    }

    private func reload() async {
        refreshing = true
        defer { refreshing = false }
        await loadReport()
        await loadLimits(force: true)
    }

    private var refreshButton: some View {
        Button { Task { await reload() } } label: {
            Label("Check Again", systemImage: "arrow.clockwise")
        }
        #if os(macOS)
        .buttonStyle(.acornSecondary(small: true))
        #endif
        .disabled(refreshing)
        .help("Read plan limits and usage again")
    }

    // MARK: Plans

    @ViewBuilder private var plans: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Text("Plans and balances").acornSectionLabel()
                Spacer()
                if let checked = store.usageLimits?.compactMap(\.checkedAt).max() {
                    Text("Checked \(checked.formatted(.relative(presentation: .named)))")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                        .contentTransition(.opacity)
                }
            }
            .padding(.horizontal, PageMetrics.labelInset)
            if let limits = store.usageLimits {
                if limits.isEmpty {
                    if let limitsError {
                        ErrorMessageView(limitsError) { Task { await loadLimits(force: true) } }
                    } else {
                        Text("No plans to show. Sign in to an agent or add an API key in Settings, and its limits show here.")
                            .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .acornCard()
                    }
                } else {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 300), spacing: 12, alignment: .top)], alignment: .leading, spacing: 12) {
                        ForEach(limits) { p in
                            UsagePlanCard(limits: p).transition(.opacity)
                        }
                    }
                    .animation(Motion.standard, value: limits)
                }
            } else if let limitsError {
                ErrorMessageView(limitsError) { Task { await loadLimits(force: true) } }
            } else {
                VStack(spacing: 0) { SkeletonRows(count: 2, avatar: true) }.acornCard(padding: 0)
            }
        }
    }

    // MARK: Report

    private var rangePicker: some View {
        SegmentedChoice(String(localized: "Time"), selection: $range, options: UsageRange.allCases, name: \.title)
        .frame(maxWidth: textScaled(380), alignment: .leading)
        .padding(.top, 6)
        .accessibilityIdentifier("usage.range")
    }

    @ViewBuilder private var reportSection: some View {
        if let reportError, report == nil || report?.range != range.rawValue {
            ErrorMessageView(reportError) { Task { await loadReport() } }
        } else if let report {
            if report.totals.turns == 0 && report.totals.totalTokens == 0 && CallUsage.words(report.totals) == nil {
                EmptyStateView(symbol: "chart.bar", title: String(localized: "No usage in this time"),
                               message: String(localized: "Tokens and costs show here once your bots have worked."))
                    .frame(minHeight: 220)
            } else {
                VStack(alignment: .leading, spacing: 18) {
                    UsageTotalsGrid(report: report)
                    if range != .today && report.days.count > 1 {
                        UsageChart(report: report)
                    }
                    UsageBreakdown(report: report)
                }
                .opacity(loading ? 0.6 : 1)
                .animation(Motion.fade, value: loading)
            }
        } else {
            VStack(spacing: 0) { SkeletonRows(count: 4, avatar: false) }.acornCard(padding: 0)
        }
    }
}

// MARK: - Formatting

enum UsageText {
    /// Dollars as dollars are written: "$1.45" beside "21.5M", in every region;
    /// "1,45 $" where the app is not English.
    private static let dollars = Locale.appNumbers

    private static func dollars(_ v: Double, _ digits: Int) -> String {
        guard Locale.appIsEnglish else {
            return v.formatted(.currency(code: "USD").presentation(.narrow).precision(.fractionLength(digits)).locale(dollars))
        }
        return "$" + v.formatted(.number.precision(.fractionLength(digits)).locale(dollars))
    }

    /// "$20"
    static func whole(_ v: Double) -> String { dollars(v, 0) }

    /// "$0.99", "<$0.01", "$0".
    static func money(_ v: Double) -> String {
        if v <= -0.005 { return "−" + money(-v) }
        if v <= 0 { return whole(0) }
        if v < 0.01 { return "<" + dollars(0.01, 2) }
        return dollars(v, v >= 1000 ? 0 : 2)
    }

    static func balance(_ v: Double, currency: String) -> String {
        currency.uppercased() == "USD" ? money(v) : "\(v.formatted(.number.precision(.fractionLength(0...1)).locale(dollars))) \(currency)"
    }

    /// When a plan window starts again: a time today or tomorrow, a weekday
    /// within the week, else a date.
    static func resets(_ date: Date, now: Date = .now) -> String {
        let s = date.timeIntervalSince(now)
        if s <= 60 { return String(localized: "resets now") }
        if s < 20 * 3600 { return String(localized: "resets \(date.formatted(date: .omitted, time: .shortened))") }
        if s < 6.5 * 86400 { return String(localized: "resets \(date.formatted(.dateTime.weekday(.abbreviated)))") }
        return String(localized: "resets \(date.formatted(.dateTime.month(.abbreviated).day()))")
    }

    static func percent(_ v: Double) -> String {
        v > 0 && v < 1 ? "<1%" : "\(Int(v.rounded()))%"
    }

    /// "58%": how much of a window is left.
    static func left(ofUsed percent: Double) -> String {
        self.percent(min(100, max(0, 100 - percent)))
    }
}

// MARK: - Plan card

/// One agent's plan windows, or one API key's balance.
struct UsagePlanCard: View {
    var limits: ProviderLimits

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                UsageSourceIcon(kind: limits.kind, id: limits.id, size: 30)
                VStack(alignment: .leading, spacing: 1) {
                    Text(limits.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                    Text(subtitle).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                }
                Spacer(minLength: 6)
                if limits.status == .error {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(AcornColor.rust)
                        .font(.system(size: 12, weight: .semibold))
                        .accessibilityLabel("Could not read")
                }
            }
            switch limits.status {
            case .error:
                VStack(alignment: .leading, spacing: 3) {
                    let error = limits.error ?? "", raw = error.isRawError
                    Text(raw || error.isEmpty ? String(localized: "Could not read the limits.") : error).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                    if raw { Text(error).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(3).truncationMode(.middle).help(error) }
                    if let hint = limits.hint { Text(hint).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                }
                .fixedSize(horizontal: false, vertical: true)
            case .notReported, .unknown:
                Text(limits.hint ?? String(localized: "\(limits.name) does not report limits."))
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            case .ok:
                if limits.windows.isEmpty && limits.balances.isEmpty {
                    Text("No limits reported.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                }
                ForEach(limits.windows) { UsageWindowRow(window: $0) }
                ForEach(Array(limits.balances.enumerated()), id: \.offset) { UsageBalanceRow(balance: $0.element) }
            }
            if let spend = limits.monthSpendUsd, limits.kind == .api {
                Text("Spent this month: \(UsageText.money(spend))")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            }
        }
        // As high as its neighbour in the row.
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .acornCard()
        .accessibilityElement(children: .combine)
    }

    private var subtitle: String {
        var parts: [String] = [limits.kind == .api ? String(localized: "API key") : String(localized: "Subscription")]
        if let plan = limits.plan, !plan.isEmpty { parts.append(plan) }
        return parts.joined(separator: " · ")
    }
}

/// What is left of a limit: full at the start, empty when it is used up.
struct LimitMeter: View {
    /// The part that is used, 0 to 1.
    var used: Double

    var body: some View {
        UsageMeter(fraction: max(0, 1 - used), tint: tint)
    }

    private var tint: Color {
        used >= 0.9 ? AcornColor.rust : used >= 0.75 ? AcornColor.amber : AcornColor.accent
    }
}

/// A bar that is filled up to a fraction.
struct UsageMeter: View {
    var fraction: Double
    var tint: Color

    var body: some View {
        GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule().fill(AcornColor.sunken)
                Capsule().fill(tint)
                    .frame(width: fraction > 0 ? max(4, geo.size.width * min(1, fraction)) : 0)
            }
        }
        .frame(height: 6)
        .animation(Motion.standard, value: fraction)
    }
}

struct UsageWindowRow: View {
    var window: LimitWindow

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(alignment: .firstTextBaseline) {
                Text(window.label).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 8)
                Text(detail).font(.acornCaption.monospacedDigit())
                    .foregroundStyle(window.usedPercent >= 100 ? AcornColor.rust : AcornColor.inkSecondary)
                    .contentTransition(.numericText())
            }
            LimitMeter(used: window.usedPercent / 100)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(window.label): \(detail)")
    }

    private var detail: String {
        var s = String(localized: "\(UsageText.left(ofUsed: window.usedPercent)) left")
        if let r = window.resetsAt { s += " · " + UsageText.resets(r) }
        return s
    }
}

struct UsageBalanceRow: View {
    var balance: LimitBalance

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(alignment: .firstTextBaseline) {
                Text(balance.label).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 8)
                Text(detail).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
            }
            if let f = balance.usedFraction { LimitMeter(used: f) }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(balance.label): \(detail)")
    }

    private var detail: String {
        let c = balance.currency
        // Some report only what is used of a limit.
        let remaining = balance.remaining ?? balance.limit.flatMap { l in balance.used.map { l - $0 } }
        switch (remaining, balance.limit, balance.used) {
        case let (r?, _, _) where r <= -0.005: return String(localized: "\(UsageText.balance(-r, currency: c)) overdrawn")
        case let (r?, l?, _): return String(localized: "\(UsageText.balance(r, currency: c)) left of \(UsageText.balance(l, currency: c))")
        case let (r?, nil, _): return String(localized: "\(UsageText.balance(r, currency: c)) left")
        case let (nil, _, u?): return String(localized: "\(UsageText.balance(u, currency: c)) used")
        default: return String(localized: "Not reported")
        }
    }
}

/// The logo of an agent or provider, else a symbol on a tinted tile.
struct UsageSourceIcon: View {
    var kind: UsageKind?
    var id: String
    var size: CGFloat
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let logo {
            LogoMark(logo: logo, size: size)
        } else {
            Image(systemName: id == CallUsage.provider ? CallUsage.symbol : kind == .api ? "key.fill" : "cpu")
                .font(.system(size: size * 0.5, weight: .semibold))
                .foregroundStyle(kind == .api ? .white : AcornColor.onAccent)
                .frame(width: textScaled(size), height: textScaled(size))
                .background((kind == .api ? AcornColor.plum : AcornColor.accent).gradient,
                            in: RoundedRectangle(cornerRadius: size * 0.26, style: .continuous))
        }
    }

    private var logo: BrandLogo? {
        if kind == .api {
            let p = store.provider(id)
            return BrandLogos.provider(id: id, kind: p?.kind, name: p?.name, baseURL: p?.baseUrl)
        }
        return BrandLogos.agent(id: id)
    }
}

// MARK: - Totals

struct UsageTotalsGrid: View {
    var report: UsageReport

    var body: some View {
        let t = report.totals
        VStack(alignment: .leading, spacing: 8) {
            // One row; every tile as tall as the tallest.
            HStack(alignment: .top, spacing: 12) {
                tile(String(localized: "Tokens"), t.totalTokens.compact,
                     String(localized: "\(t.inputTokens.compact) in · \(t.outputTokens.compact) out · \(t.cacheTokens.compact) cache"))
                tile(String(localized: "API spend"), (t.costEstimated ? "≈ " : "") + UsageText.money(t.costUsd), spendNote)
                tile(String(localized: "Turns"), "\(t.turns)", report.byBot.count == 1 ? String(localized: "1 bot") : String(localized: "\(report.byBot.count) bots"))
            }
            .fixedSize(horizontal: false, vertical: true)
            if t.agentCostUsd >= 0.01 {
                Text("Subscription agents did work worth about \(UsageText.money(t.agentCostUsd)) at API prices. That is not billed.")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var spendNote: String {
        let t = report.totals
        var s: String
        if t.costUsd <= 0 { s = String(localized: "No API keys used") } else if t.costEstimated { s = String(localized: "Estimated at list prices") } else { s = String(localized: "As your providers report it") }
        if t.unpricedTurns > 0 { s += " · " + String(localized: "\(t.unpricedTurns) without a price") }
        return s
    }

    private func tile(_ title: String, _ value: String, _ note: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title).acornSectionLabel()
            Text(value).font(.acornDisplay(24)).foregroundStyle(AcornColor.ink).monospacedDigit()
                .contentTransition(.numericText())
                .lineLimit(1).minimumScaleFactor(0.7)
            Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(3)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .acornCard()
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Chart

/// Tokens per day, split into input, output and cache.
struct UsageChart: View {
    var report: UsageReport
    @State private var selected: Date?

    private struct Bar: Identifiable {
        var day: Date
        var part: String
        var tokens: Int
        var id: String { "\(day.timeIntervalSince1970)-\(part)" }
    }

    private var bars: [Bar] {
        let zone = report.zone
        return report.days.flatMap { d -> [Bar] in
            guard let day = d.day(in: zone) else { return [] }
            return [Bar(day: day, part: String(localized: "Output"), tokens: d.totals.outputTokens),
                    Bar(day: day, part: String(localized: "Input"), tokens: d.totals.inputTokens),
                    Bar(day: day, part: String(localized: "Cache"), tokens: d.totals.cacheTokens)]
        }
    }

    private var selectedDay: UsageDay? {
        guard let selected else { return nil }
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = report.zone
        return report.days.first { d in d.day(in: report.zone).map { cal.isDate($0, inSameDayAs: selected) } ?? false }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline) {
                Text("Tokens per day").acornSectionLabel()
                Spacer()
                if let d = selectedDay, let day = d.day(in: report.zone) {
                    Text("\(day.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day())): \(d.totals.totalTokens.tokens)"
                         + (d.totals.costUsd > 0 ? " · \(UsageText.money(d.totals.costUsd))" : ""))
                        .font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
                        .transition(.opacity)
                }
            }
            Chart {
                ForEach(bars) { b in
                    BarMark(x: .value("Day", b.day, unit: .day), y: .value("Tokens", b.tokens))
                        .foregroundStyle(by: .value("Kind", b.part))
                        .opacity(selected == nil || selectedDay?.day(in: report.zone) == b.day ? 1 : 0.45)
                }
            }
            .chartForegroundStyleScale([String(localized: "Output"): AcornColor.plum, String(localized: "Input"): AcornColor.accent, String(localized: "Cache"): AcornColor.accent.opacity(0.3)])
            .chartLegend(position: .bottom, alignment: .leading, spacing: 10)
            .chartYAxis {
                AxisMarks(position: .leading, values: .automatic(desiredCount: 4)) { value in
                    AxisGridLine().foregroundStyle(AcornColor.hairline)
                    AxisValueLabel { if let v = value.as(Int.self) { Text(v.compact) } }
                }
            }
            .chartXAxis {
                AxisMarks(values: .stride(by: .day, count: report.days.count > 10 ? 7 : 1)) { _ in
                    AxisValueLabel(format: report.days.count > 10 ? .dateTime.month(.abbreviated).day() : .dateTime.weekday(.abbreviated), centered: true)
                }
            }
            .chartXSelection(value: $selected)
            .environment(\.timeZone, report.zone)
            .frame(height: 180)
            .animation(Motion.quick, value: selected)
            .accessibilityLabel("Tokens per day")
        }
        .acornCard()
    }
}

// MARK: - Breakdown

struct UsageBreakdown: View {
    var report: UsageReport
    @Environment(AcornStore.self) private var store
    @AppStorage("usage.breakdown") private var by = Dimension.bot

    enum Dimension: String, CaseIterable, Identifiable {
        case bot, model, provider, routine
        var id: String { rawValue }
        var title: String {
            switch self {
            case .bot: String(localized: "Bots")
            case .model: String(localized: "Models")
            case .provider: String(localized: "Providers")
            case .routine: String(localized: "Routines")
            }
        }
    }

    private var dimensions: [Dimension] {
        Dimension.allCases.filter { $0 != .routine || !report.byRoutine.isEmpty }
    }

    private var dimension: Dimension {
        dimensions.contains(by) ? by : .bot
    }

    private var groups: [UsageGroup] {
        switch dimension {
        case .bot: report.byBot
        case .model: report.byModel
        case .provider: report.byProvider
        case .routine: report.byRoutine
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            SegmentedChoice(String(localized: "Group by"), selection: $by, options: dimensions, name: \.title)
            .frame(maxWidth: textScaled(380), alignment: .leading)
            let list = groups
            let most = max(1, list.map(\.totals.totalTokens).max() ?? 1)
            VStack(spacing: 0) {
                if list.isEmpty {
                    Text(dimension == .routine ? "No routine ran in this time." : "Nothing in this time.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .groupRow(vertical: 12)
                }
                ForEach(Array(list.enumerated()), id: \.element.id) { idx, g in
                    if idx > 0 { RowDivider(inset: 54) }
                    row(g, share: Double(g.totals.totalTokens) / Double(most))
                }
            }
            .acornGroup()
            .animation(Motion.standard, value: by)
            if report.totals.costEstimated, let asOf = report.pricesAsOf {
                Text("API costs are estimates at list prices from \(asOf), unless the provider reports the real cost.")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let asOf = report.voicePricesAsOf {
                Text(CallUsage.note(asOf: asOf))
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func row(_ g: UsageGroup, share: Double) -> some View {
        HStack(spacing: 12) {
            icon(g).frame(width: textScaled(30), height: textScaled(30))
            VStack(alignment: .leading, spacing: 5) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(title(g)).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                        if let sub = subtitle(g) {
                            Text(sub).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                        }
                    }
                    Spacer(minLength: 8)
                    VStack(alignment: .trailing, spacing: 1) {
                        Text(g.totals.totalTokens == 0 && CallUsage.words(g.totals) != nil ? String(localized: "Voice") : g.totals.totalTokens.tokens).font(.acornCallout.monospacedDigit()).foregroundStyle(AcornColor.ink)
                        Text(cost(g)).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
                    }
                }
                UsageMeter(fraction: share, tint: AcornColor.accent.opacity(0.75))
            }
        }
        .groupRow(vertical: 10)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private func icon(_ g: UsageGroup) -> some View {
        switch dimension {
        case .bot:
            if let bot = store.bot(g.id) {
                BotAvatar(bot: bot, size: 30)
            } else {
                Image(systemName: "person.crop.circle.badge.questionmark").font(.system(size: 18)).foregroundStyle(AcornColor.inkTertiary)
            }
        case .model, .provider:
            UsageSourceIcon(kind: g.kind, id: g.provider ?? g.id, size: 26)
        case .routine:
            IconTile(symbol: "clock.arrow.circlepath", tint: AcornColor.sky, size: 26)
        }
    }

    private func title(_ g: UsageGroup) -> String {
        switch dimension {
        case .model:
            if g.id.isEmpty { return String(localized: "Default model") }
            if g.provider == CallUsage.provider { return g.name }
            return store.modelName(for: brain(g, model: g.id)) ?? g.name
        default:
            return g.name.isEmpty ? g.id : g.name
        }
    }

    private func subtitle(_ g: UsageGroup) -> String? {
        switch dimension {
        case .bot, .model:
            if let used = CallUsage.words(g.totals) { return used }
            guard let p = g.provider, !p.isEmpty else { return nil }
            if p == CallUsage.provider { return String(localized: "Voice calls") }
            return store.sourceName(for: brain(g, model: nil))
        case .provider:
            return CallUsage.words(g.totals) ?? (g.kind == .api ? String(localized: "API key") : String(localized: "Subscription"))
        case .routine:
            return g.totals.turns == 1 ? String(localized: "1 run") : String(localized: "\(g.totals.turns) turns")
        }
    }

    private func brain(_ g: UsageGroup, model: String?) -> Brain {
        g.kind == .api ? Brain(kind: .api, provider: g.provider, model: model) : Brain(kind: .acp, agentId: g.provider, model: model)
    }

    private func cost(_ g: UsageGroup) -> String {
        if g.totals.costUsd > 0 { return (g.totals.costEstimated ? "≈ " : "") + UsageText.money(g.totals.costUsd) }
        if g.totals.unpricedTurns > 0 { return String(localized: "No price") }
        if g.kind == .acp || (dimension == .bot && g.totals.agentCostUsd > 0) { return String(localized: "On a plan") }
        return UsageText.money(0)
    }
}
