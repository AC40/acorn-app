import SwiftUI
import AcornKit

/// On the Usage page: what all bots together may cost in a month, and the
/// bots with a limit of their own.
struct SpendingLimitsGroup: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: PageMetrics.spacing) {
            if let s = store.spending {
                SettingsGroup(String(localized: "Spending limits"), footer: String(localized: "At the limit, turns on an API key stop and no new voice call starts. Acorn tells you at 80%. Subscriptions are not counted, and neither are models without a known price. Costs can be estimates, so also set a limit at your provider. Each bot can have its own limit in its Brain settings.")) {
                    SpendingLimitRow(title: String(localized: "All bots together"), limit: s.limitUsd, spent: s.spentUsd, resetsAt: s.resetsAt)
                }
                BotsWithOwn(what: .spending)
            }
        }
        .task(id: store.usageTick) { await store.loadSpending() }
    }
}

/// The limit of one bot, in its Brain settings.
struct BotSpendingGroup: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        // Not a `Group`: with nothing in it, its task would never begin.
        VStack(spacing: 0) {
            if let s = store.spending {
                let own = s.bot(bot.id)
                SettingsGroup(String(localized: "Spending limit"), footer: String(localized: "At the limit, \(bot.name) stops work on an API key until you raise it or a new month starts. Subscriptions are not counted.")) {
                    SpendingLimitRow(title: String(localized: "Monthly limit"), bot: bot.id, limit: own?.limitUsd, spent: own?.spentUsd ?? 0, resetsAt: s.resetsAt)
                    BotOwnNote(what: .spending, bot: bot)
                }
            }
        }
        .task { await store.loadSpending() }
    }
}

/// A limit with a menu to change it, and how much of it is left.
private struct SpendingLimitRow: View {
    var title: String
    var bot: String?
    var limit: Double?
    var spent: Double
    var resetsAt: Date?
    @Environment(AcornStore.self) private var store
    @State private var typing = false
    @State private var typed = ""
    @State private var error: AcornError?

    private static let choices: [Double] = [5, 10, 25, 50, 100]

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(spacing: Space.m) {
                VStack(alignment: .leading, spacing: 1) {
                    Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                    Text(SpendingText.month(spent, limit: limit, resetsAt: resetsAt)).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: Space.s)
                menu
            }
            if let limit { LimitMeter(used: spent / limit).accessibilityHidden(true) }
            if let error { ErrorMessageView(error) }
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
        .alert("Monthly limit", isPresented: $typing) {
            TextField("Dollars", text: $typed)
                #if os(iOS)
                .keyboardType(.decimalPad)
                #endif
            Button("Cancel", role: .cancel) {}
            Button("Save") { saveTyped() }
        } message: { Text("In US dollars, for one month.") }
    }

    private var menu: some View {
        ChoiceMenu(title, value: limit.map(SpendingText.dollars) ?? String(localized: "None (limit)", defaultValue: "None")) {
            Button { save(nil) } label: { CheckedLabel(String(localized: "No Limit"), isOn: limit == nil) }
            Divider()
            ForEach(Self.choices, id: \.self) { v in
                Button { save(v) } label: { CheckedLabel(SpendingText.dollars(v), isOn: limit == v) }
            }
            Divider()
            Button("Another Amount…") {
                typed = limit.map(SpendingText.dollars) ?? ""
                typing = true
            }
        }
        .accessibilityIdentifier("spending.limit.\(bot ?? "all")")
    }

    private func saveTyped() {
        guard let v = Spending.amount(typed) else {
            error = AcornError(code: "invalid_input", message: String(localized: "“\(typed)” is not an amount."), hint: String(localized: "Write dollars, for example 40."))
            return
        }
        save(v)
    }

    private func save(_ usd: Double?) {
        error = nil
        Task { do { try await store.setSpendingLimit(usd, bot: bot) } catch { self.error = AcornError.from(error) } }
    }
}

enum SpendingText {
    /// "$25", "$12.50": a limit has cents only when somebody typed them.
    static func dollars(_ v: Double) -> String {
        v == v.rounded() ? UsageText.whole(v) : UsageText.money(v)
    }

    /// "$21.80 left of $25 · resets Jan 1"; without a limit, or above it, "$3.20 spent this month".
    static func month(_ spent: Double, limit: Double?, resetsAt: Date?) -> String {
        guard let limit else { return String(localized: "\(UsageText.money(spent)) spent this month") }
        let text = spent <= limit ? String(localized: "\(UsageText.money(limit - spent)) left of \(dollars(limit))")
            : String(localized: "\(UsageText.money(spent)) spent this month")
        return text + (resetsAt.map { " · " + UsageText.resets($0) } ?? "")
    }
}
