import SwiftUI

/// What Acorn decided without a person: by the safety check, by a rule, or
/// by a bot's setting. Newest first, by day.
struct DecisionsSheet: View {
    @Environment(AcornStore.self) private var store
    @State private var filter: AutoDecisionFilter
    @State private var typed = ""
    @State private var list: [AutoDecision]?
    @State private var next: String?
    @State private var loadingMore = false
    @State private var error: AcornError?
    @State private var open: String?
    private let botId: String?

    init(botId: String?) {
        self.botId = botId
        _filter = State(initialValue: AutoDecisionFilter(botId: botId))
    }

    private enum Lane: String, CaseIterable, Identifiable {
        case all, stopped, check, rules, preset
        var id: String { rawValue }
        var title: String {
            switch self {
            case .all: return String(localized: "All")
            case .stopped: return String(localized: "Stopped")
            case .check: return String(localized: "Safety check")
            case .rules: return String(localized: "Rules")
            case .preset: return String(localized: "Bot's setting")
            }
        }
    }

    private var lane: Lane {
        if filter.decision == .deny { return .stopped }
        switch filter.by {
        case .review: return .check
        case .rule: return .rules
        case .preset: return .preset
        case nil: return .all
        }
    }

    var body: some View {
        SheetScaffold(String(localized: "Decided Without You"), size: CGSize(width: 640, height: 640), cancelTitle: String(localized: "Done")) {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    filters
                    if let error { ErrorMessageView(error) { Task { await load() } } }
                    if let list {
                        if list.isEmpty { empty } else { days(list) }
                    } else if error == nil {
                        SkeletonRows(count: 5, avatar: false)
                    }
                }
                .padding(20)
            }
            .background(AcornColor.page)
        }
        .task(id: filter) { await load() }
        // One request when the typing pauses, not one per letter.
        .task(id: typed) {
            guard typed != filter.query else { return }
            try? await Task.sleep(for: .milliseconds(300))
            if !Task.isCancelled { filter.query = typed }
        }
        .accessibilityIdentifier("decisions.sheet")
    }

    private var filters: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                SearchField(String(localized: "Find a command, an address, a reason"), text: $typed)
                    .accessibilityIdentifier("decisions.search")
                if botId == nil && store.bots.count > 1 {
                    Menu {
                        Picker("Bot", selection: $filter.botId) {
                            Text("All bots").tag(String?.none)
                            ForEach(store.bots) { b in Text(b.name).tag(Optional(b.id)) }
                        }
                        .pickerStyle(.inline)
                    } label: {
                        Chip(store.bot(filter.botId)?.name ?? String(localized: "All bots"), icon: "line.3.horizontal.decrease", isOn: filter.botId != nil)
                    }
                    .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
                    .accessibilityLabel("Filter by bot")
                }
            }
            FlowLayout(spacing: 6) {
                ForEach(Lane.allCases) { l in
                    Button { choose(l) } label: { Chip(l.title, isOn: l == lane) }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(l == lane ? [.isButton, .isSelected] : .isButton)
                }
            }
        }
    }

    private func choose(_ l: Lane) {
        filter.decision = l == .stopped ? .deny : nil
        filter.by = l == .check ? .review : l == .rules ? .rule : l == .preset ? .preset : nil
    }

    @ViewBuilder private var empty: some View {
        if filter.isOpen {
            EmptyStateView(symbol: "checkmark.shield", title: String(localized: "Nothing yet"),
                           message: String(localized: "When a bot acts without asking you, the action and the reason show here for 60 days. Reading and searching are left out."))
                .frame(maxWidth: .infinity).padding(.vertical, 30)
        } else {
            Text("Nothing matches.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).padding(.vertical, 20)
        }
    }

    @ViewBuilder private func days(_ list: [AutoDecision]) -> some View {
        ForEach(DecisionDay.days(list)) { day in
            VStack(alignment: .leading, spacing: 6) {
                Text(day.title).acornSectionLabel().padding(.horizontal, PageMetrics.labelInset)
                VStack(spacing: 0) {
                    ForEach(Array(day.decisions.enumerated()), id: \.element.id) { i, d in
                        if i > 0 { RowDivider(inset: 46) }
                        DecisionRow(decision: d, showsBot: filter.botId == nil, isOpen: open == d.id,
                                    toggle: { Motion.toggle(opening: open != d.id) { open = open == d.id ? nil : d.id } },
                                    changed: replace)
                    }
                }
                .acornGroup()
            }
        }
        if next != nil {
            Button { Task { await more() } } label: {
                HStack(spacing: 6) {
                    if loadingMore { ProgressView().controlSize(.mini) }
                    Text("Show older")
                }
            }
            .buttonStyle(.acornSecondary(small: true)).disabled(loadingMore)
            .frame(maxWidth: .infinity)
        }
    }

    private func replace(_ d: AutoDecision) {
        if let i = list?.firstIndex(where: { $0.id == d.id }) { list?[i] = d }
    }

    private func load() async {
        error = nil
        do {
            let page = try await store.api.autoDecisions(filter)
            guard !Task.isCancelled else { return }
            withAnimation(Motion.standard) { (list, next) = (page.decisions, page.next) }
        } catch {
            guard !Task.isCancelled else { return }
            self.error = AcornError.from(error)
        }
    }

    private func more() async {
        guard let before = next, !loadingMore else { return }
        loadingMore = true
        defer { loadingMore = false }
        let asked = filter
        do {
            let page = try await store.api.autoDecisions(asked, before: before)
            // Another filter was chosen while this one loaded.
            guard asked == filter else { return }
            let known = Set(list?.map(\.id) ?? [])
            list = (list ?? []) + page.decisions.filter { !known.contains($0.id) }
            next = page.next
        } catch { self.error = AcornError.from(error) }
    }
}

/// The decisions of one day.
struct DecisionDay: Identifiable {
    var date: Date
    var decisions: [AutoDecision]
    var id: Date { date }

    var title: String {
        let c = Calendar.current
        if c.isDateInToday(date) { return String(localized: "Today") }
        if c.isDateInYesterday(date) { return String(localized: "Yesterday") }
        return date.formatted(.dateTime.weekday(.wide).day().month(.wide))
    }

    static func days(_ list: [AutoDecision], calendar: Calendar = .current) -> [DecisionDay] {
        var out: [DecisionDay] = []
        for d in list {
            let day = calendar.startOfDay(for: d.at)
            if out.last?.date == day { out[out.count - 1].decisions.append(d) } else { out.append(DecisionDay(date: day, decisions: [d])) }
        }
        return out
    }
}

struct DecisionRow: View {
    var decision: AutoDecision
    var showsBot: Bool
    var isOpen: Bool
    var toggle: () -> Void
    var changed: (AutoDecision) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss

    private var bot: String { store.bot(decision.botId)?.name ?? String(localized: "A bot") }

    var body: some View {
        let d = decision
        VStack(alignment: .leading, spacing: 0) {
            Button(action: toggle) {
                HStack(alignment: .top, spacing: 10) {
                    SymbolTile(symbol, tint: tint, size: 24)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(d.what).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(isOpen ? nil : 1).truncationMode(.middle)
                        if !isOpen, let p = d.extraPreview {
                            Text(ToolTitle.shortPath(p)).font(d.isCommand ? .acornMono : .acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle)
                        }
                        Text(meta).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                    }
                    Spacer(minLength: 6)
                    Text(d.at.formatted(date: .omitted, time: .shortened)).font(.acornMicro).monospacedDigit().foregroundStyle(AcornColor.inkTertiary)
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                        .rotationEffect(.degrees(isOpen ? 90 : 0)).padding(.top, 3)
                }
                .groupRow(vertical: 9)
                .contentShape(Rectangle())
            }
            .buttonStyle(.acornRow)
            .accessibilityElement(children: .combine)
            .accessibilityHint(isOpen ? "Hide details" : "Show details")
            if isOpen {
                DecisionDetail(decision: d, bot: bot, openChat: {
                    app.open(decision: d)
                    dismiss()
                }, changed: changed)
                .padding(.leading, 46).padding(.trailing, 12).padding(.bottom, 12)
                .transition(.reveal)
            }
        }
    }

    private var symbol: String {
        if decision.isBlocked { return decision.overruled ? "arrow.uturn.backward" : "xmark.shield.fill" }
        switch decision.by {
        case .review: return "checkmark.shield"
        case .rule: return "list.bullet"
        case .preset: return "slider.horizontal.3"
        }
    }
    private var tint: Color {
        decision.isBlocked ? (decision.overruled ? AcornColor.amber : AcornColor.rust) : decision.by == .review ? AcornColor.moss : AcornColor.inkSecondary
    }

    private var meta: String {
        let verb = decision.isBlocked ? String(localized: "Stopped") : String(localized: "Allowed")
        let who: String = switch decision.by {
        case .review: String(localized: "by the safety check")
        case .rule: String(localized: "by a rule")
        case .preset: String(localized: "by the bot's setting")
        }
        var parts = ["\(verb) \(who)"]
        if showsBot { parts.insert(bot, at: 0) }
        if decision.overruled { parts.append(String(localized: "you allowed it")) }
        if decision.madeRule != nil { parts.append(String(localized: "rule made")) }
        return parts.joined(separator: " · ")
    }
}

/// The reason, what exactly it was, and what the user can do about it.
private struct DecisionDetail: View {
    var decision: AutoDecision
    var bot: String
    var openChat: () -> Void
    var changed: (AutoDecision) -> Void
    @Environment(AcornStore.self) private var store
    /// The decision with the rules it can become.
    @State private var full: AutoDecision?
    @State private var making = false
    @State private var action = RuleAction.allow
    @State private var scope: RuleScope?
    @State private var busy = false
    @State private var error: AcornError?
    @State private var made: ApprovalRule?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if !decision.reason.isEmpty {
                Text(why).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
            if !decision.outside.isEmpty {
                Text("\(bot) had read text from others: \(OutsideText.list(decision.outside, max: 6)).")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).fixedSize(horizontal: false, vertical: true)
            }
            if let p = decision.extraPreview {
                CodeBlockView(code: decision.isCommand ? p : ToolTitle.shortPath(p), language: decision.isCommand ? "sh" : nil, label: decision.isCommand ? String(localized: "Command") : String(localized: "Details"), maxHeight: 200, wraps: true)
            }
            if let made {
                Label(made.description, systemImage: "checkmark.circle.fill").font(.acornCallout).foregroundStyle(AcornColor.moss)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if making { maker.transition(.reveal) } else { buttons }
            if let error { ErrorMessageView(error) }
        }
        .task {
            guard full == nil else { return }
            do { full = try await store.api.autoDecision(decision.id) } catch {
                let e = AcornError.from(error)
                if e.code != "cancelled" { self.error = e }
            }
        }
    }

    private var why: String {
        switch decision.by {
        case .review: return decision.reason
        case .rule: return String(localized: "Your rule: \(decision.reason)")
        case .preset: return String(localized: "\(bot) is set to “\(decision.reason)”.")
        }
    }

    private var buttons: some View {
        FlowLayout(spacing: 8) {
            if decision.canOverrule, let id = decision.requestId {
                OverruleButton(requestId: id, bot: bot) {
                    var d = decision
                    d.overruled = true
                    changed(d)
                }
            }
            if let full, !full.ruleChoices.isEmpty, made == nil {
                Button("Make a Rule…") {
                    // What the user most likely wants to change about it.
                    action = decision.isBlocked ? .allow : decision.by == .review ? .allow : .ask
                    Motion.toggle(opening: true) { making = true }
                }
                .buttonStyle(.acornSecondary(small: true))
                .accessibilityIdentifier("decisions.rule")
            }
            Button("Open in Chat", action: openChat).buttonStyle(.acornSecondary(small: true))
        }
    }

    @ViewBuilder private var maker: some View {
        if let full {
            VStack(alignment: .leading, spacing: 10) {
                SegmentedChoice(String(localized: "From now on"), selection: $action, options: [.allow, .ask, .deny]) { $0 == .allow ? String(localized: "Allow") : $0 == .deny ? String(localized: "Block") : String(localized: "Ask me") }
                .fixedSize()
                .accessibilityLabel("What happens from now on")
                RuleChoiceList(choices: full.ruleChoices, bot: bot, isCommand: decision.isCommand, scope: $scope)
                RuleEndPicker(choices: full.endChoices, scope: $scope)
                RulePreviewLine(input: scope?.previewInput(full.ruleChoices, bot: decision.botId, action: action))
                HStack(spacing: 8) {
                    Button { make() } label: {
                        HStack(spacing: 5) {
                            if busy { ProgressView().controlSize(.mini) }
                            Text("Make rule")
                        }
                    }
                    .buttonStyle(.acornPrimary(small: true)).disabled(busy)
                    Button("Back") { Motion.toggle(opening: false) { making = false } }.buttonStyle(.acornSecondary(small: true))
                }
            }
        }
    }

    private func make() {
        busy = true
        error = nil
        Task {
            do {
                let rule = try await store.makeRule(from: decision, action: action, scope: scope)
                Haptics.success()
                var d = decision
                d.madeRule = rule.id
                Motion.toggle(opening: false) { made = rule; making = false }
                changed(d)
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            busy = false
        }
    }
}
