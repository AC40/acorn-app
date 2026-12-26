import SwiftUI

extension EnvironmentValues {
    /// The seq of the user's last message in the thread that is shown. An
    /// error above it is history: the user went on in another way.
    @Entry var threadLastUserSeq = 0
}

/// A turn that failed or was cut off: why, what had already run, and the
/// buttons that help against this cause.
struct TurnErrorCard: View {
    var item: Item
    var data: ErrorData
    var recovery: Recovery
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.threadKind) private var kind
    @Environment(\.threadLastUserSeq) private var lastUserSeq
    @State private var working = false
    @State private var error: AcornError?
    @State private var signingIn: AgentInfo?
    @State private var addingKey: ProviderSlot?

    private var bot: Bot? { store.bot(recovery.botId ?? kind.side?.botId) }
    /// The user has written something since: nothing here is urgent.
    private var isPast: Bool { recovery.state == .open && lastUserSeq > item.seq }

    private var plan: RecoveryPlan {
        RecoveryPlan(recovery: recovery, message: item.text ?? String(localized: "Something went wrong."), hint: data.hint, botName: bot?.name,
                     newBrain: bot.flatMap { $0.brain == recovery.brain ? nil : store.brainName($0.brain) }, agent: agent, provider: provider,
                     fallback: recovery.spending?.fallback.map(store.brainName), maySpend: bot.flatMap { bot in store.spending.map { !$0.stops(bot.id) } } ?? false,
                     maySetUp: store.maySetUp)
    }

    var body: some View {
        Group {
            if recovery.state == .resumed { resumed } else { card }
        }
        .contextMenu { menu }
        .sheet(item: $signingIn) { AgentSignInSheet(agent: $0) }
        .sheet(item: $addingKey) { ProviderKeySheet(id: $0.id, kind: $0.kind, existing: $0.provider) }
        // Agents and keys are only loaded where they are shown.
        .task {
            if recovery.state == .open, [.signedOut, .key, .notInstalled].contains(recovery.cause), store.agents.isEmpty || store.providers.isEmpty {
                await store.refreshAgents()
            }
            if recovery.state == .open, recovery.cause == .spending { await store.loadSpending() }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("turn.error")
    }

    // MARK: States

    /// Taken up later: one quiet line.
    private var resumed: some View {
        let plan = plan, headline = plan.headline
        return HStack(alignment: .firstTextBaseline, spacing: 6) {
            Image(systemName: "arrow.turn.down.right").foregroundStyle(AcornColor.inkTertiary).accessibilityHidden(true)
            Text("\(headline)\(headline.last.map { ".!?…".contains($0) } == true ? "" : ".") \(plan.name) went on after that.").foregroundStyle(AcornColor.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .font(.acornCaption)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 2)
    }

    private var card: some View {
        let plan = plan
        return HStack(alignment: .top, spacing: Space.s) {
            Image(systemName: look.symbol).font(.system(size: 13, weight: .semibold)).foregroundStyle(look.tint)
                .frame(width: textScaled(18)).padding(.top, 1)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(plan.headline).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("error.message")
                    if plan.headline != plan.message {
                        Text(plan.message).font(.acornMono).foregroundStyle(AcornColor.inkSecondary).lineLimit(6)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if recovery.cause == .limit { LimitLine(recovery: recovery) }
                    if let advice = plan.advice {
                        Text(markdown: advice).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if let note = recovery.note, !note.isEmpty {
                        Text(note).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .textSelection(.enabled)
                if !isPast {
                    if recovery.ran > 0 || !recovery.unclear.isEmpty { WorkSoFar(recovery: recovery, name: plan.name) }
                    if let error { ErrorMessageView(error) }
                    controls(plan)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(Space.m)
        .acornSurface(look.tint.opacity(0.08), radius: Radius.m, stroke: look.tint.opacity(0.22))
    }

    @ViewBuilder private func controls(_ plan: RecoveryPlan) -> some View {
        if recovery.state == .queued {
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text("Goes on as soon as \(plan.midName) is free.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                Spacer(minLength: 0)
                Button("Don’t Go On") { run { try await $0.setAutoResume(item, false) } }.buttonStyle(.acornSecondary(small: true))
            }
        } else {
            if plan.canWaitForLimit {
                Toggle(isOn: Binding(get: { recovery.state == .waiting }, set: { on in run { try await $0.setAutoResume(item, on) } })) {
                    Text("Go on by itself when the limit resets").font(.acornCallout).foregroundStyle(AcornColor.ink)
                }
                .toggleStyle(.switch).tint(AcornColor.moss)
                #if os(macOS)
                .controlSize(.small)
                #endif
                .spokenAsOneSwitch()
                .disabled(working)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityIdentifier("turn.auto")
            }
            FlowLayout(spacing: 8) { buttons(plan) }
            if !store.maySetUp, recovery.cause != .interrupted { LimitedLine(String(localized: "Fix this on a device that may do everything.")) }
        }
    }

    // MARK: Buttons

    @ViewBuilder private func buttons(_ plan: RecoveryPlan) -> some View {
        ForEach(Array(plan.steps.enumerated()), id: \.element) { i, step in
            Button { act(step) } label: {
                HStack(spacing: 5) {
                    if working, step == .goOn || step == .install || step == .fallback { ProgressView().controlSize(.mini) }
                    Text(plan.title(step))
                }
            }
            .modifier(StepStyle(primary: i == 0))
            .disabled(working || (step == .install && agent?.installing == true))
            .help(plan.help(step))
            .accessibilityIdentifier("turn.\(step)")
        }
    }

    private struct StepStyle: ViewModifier {
        var primary: Bool
        func body(content: Content) -> some View {
            if primary { content.buttonStyle(.acornPrimary(small: true)) } else { content.buttonStyle(.acornSecondary(small: true)) }
        }
    }

    private func act(_ step: RecoveryPlan.Step) {
        Haptics.tap()
        switch step {
        case .signIn:
            if let agent { signingIn = agent } else {
                run { store in
                    await store.refreshAgents()
                    guard let a = store.agents.first(where: { $0.id == recovery.source.id }) else {
                        throw AcornError(code: "agent", message: String(localized: "\(recovery.source.name) is not on the server any more."), hint: String(localized: "Choose another brain."))
                    }
                    signingIn = a
                }
            }
        case .key:
            addingKey = .init(id: recovery.source.id, name: provider?.name ?? recovery.source.id, kind: provider?.kind ?? ProviderKind(rawValue: recovery.source.id) ?? .openaiCompatible, provider: provider)
        case .install: run { try await $0.installAgent(recovery.source.id) }
        case .raise:
            if recovery.spending?.forAll == true { app.openLibrary(.usage) } else if let bot { app.openBotSettings(bot.id, .brain) }
        case .fallback:
            guard let bot else { return }
            run { store in
                try await store.useFallbackAtLimit(bot: bot.id)
                if recovery.canRetry { try await store.retry(item) }
            }
        case .brain: changeBrain()
        case .goOn: run { try await $0.retry(item) }
        }
    }

    /// The picker at the message field, or the bot's settings where the
    /// field has none (a group, a side question).
    private func changeBrain() {
        guard let bot else { return }
        switch kind {
        case .chat, .task: app.showsBrainPickerFor = bot.id
        case .group, .side: app.botSettings = .init(botId: bot.id, section: .brain)
        }
    }

    private func run(_ call: @escaping @MainActor (AcornStore) async throws -> Void) {
        guard !working else { return }
        working = true
        error = nil
        Task {
            do { try await call(store) } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            working = false
        }
    }

    @ViewBuilder private var menu: some View {
        if recovery.state != .resumed, recovery.canRetry, recovery.state != .queued {
            Button(plan.goesOn ? "Continue" : "Try Again", systemImage: "arrow.clockwise") { act(.goOn) }
        }
        if bot != nil { Button("Change Brain…", systemImage: "brain") { changeBrain() } }
        Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy([plan.message, data.hint].compactMap { $0 }.joined(separator: "\n")) }
    }

    private var agent: AgentInfo? { recovery.source.isAgent ? store.agents.first { $0.id == recovery.source.id } : nil }
    private var provider: ProviderInfo? { recovery.source.isAgent ? nil : store.providers.first { $0.id == recovery.source.id } }

    private var look: (symbol: String, tint: Color) {
        switch recovery.cause {
        case .limit: ("hourglass", AcornColor.amber)
        case .spending: ("dollarsign.circle", AcornColor.amber)
        case .interrupted: ("exclamationmark.arrow.circlepath", AcornColor.amber)
        case .signedOut: ("person.crop.circle.badge.exclamationmark", AcornColor.rust)
        case .key: ("key.slash", AcornColor.rust)
        default: ("exclamationmark.triangle.fill", AcornColor.rust)
        }
    }
}

/// When the limit starts again, and when the work goes on by itself.
private struct LimitLine: View {
    var recovery: Recovery

    var body: some View {
        if let resets = recovery.resetsAt {
            TimelineView(.everyMinute) { context in
                Text(Self.words(resets: resets, resumes: recovery.state == .waiting ? recovery.resumeAt : nil, now: context.date))
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    static func words(resets: Date, resumes: Date?, now: Date) -> String {
        if let resumes {
            return resumes <= now ? String(localized: "The limit started again. It goes on in a moment.") : String(localized: "Goes on by itself \(LimitTime.at(resumes, now: now)).")
        }
        return resets <= now ? String(localized: "The limit has started again.") : String(localized: "Starts again \(LimitTime.at(resets, now: now)) (\(LimitTime.left(until: resets, now: now))).")
    }
}

/// The words for the time a limit starts again.
enum LimitTime {
    /// "at 14:36", "tomorrow at 09:00", "on Thu 24 Dec at 09:00".
    static func at(_ date: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        let time = date.formatted(date: .omitted, time: .shortened)
        return switch day(of: date, now: now, calendar: calendar) {
        case .today: String(localized: "at \(time)")
        case .tomorrow: String(localized: "tomorrow at \(time)")
        case .later(let day): String(localized: "on \(day) at \(time)")
        }
    }

    /// "until 14:36", "until tomorrow at 09:00", "until Thu 24 Dec at 09:00".
    static func until(_ date: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        let time = date.formatted(date: .omitted, time: .shortened)
        return switch day(of: date, now: now, calendar: calendar) {
        case .today: String(localized: "until \(time)")
        case .tomorrow: String(localized: "until tomorrow at \(time)")
        case .later(let day): String(localized: "until \(day) at \(time)")
        }
    }

    /// `later` with its name: "Thu 24 Dec".
    private enum Day { case today, tomorrow, later(String) }

    private static func day(of date: Date, now: Date, calendar: Calendar) -> Day {
        if calendar.isDate(date, inSameDayAs: now) { return .today }
        if let next = calendar.date(byAdding: .day, value: 1, to: now), calendar.isDate(date, inSameDayAs: next) { return .tomorrow }
        return .later(date.formatted(.dateTime.weekday(.abbreviated).day().month(.abbreviated)))
    }

    /// "in 12 min", "in 2 h 5 min", "in 3 days".
    static func left(until date: Date, now: Date = Date()) -> String {
        let minutes = max(1, Int((date.timeIntervalSince(now) / 60).rounded(.up)))
        if minutes < 60 { return String(localized: "in \(minutes) min") }
        if minutes < 24 * 60 { return minutes % 60 == 0 ? String(localized: "in \(minutes / 60) h") : String(localized: "in \(minutes / 60) h \(minutes % 60) min") }
        let days = Int((Double(minutes) / 1440).rounded())
        return days == 1 ? String(localized: "in 1 day") : String(localized: "in \(days) days")
    }
}

/// The actions that ran before the turn ended, and those nobody knows about.
private struct WorkSoFar: View {
    var recovery: Recovery
    var name: String

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if recovery.ran > 0 {
                row("checkmark.circle.fill", AcornColor.moss, recovery.ran == 1 ? String(localized: "Already done") : String(localized: "\(recovery.ran) actions already done"), lines(recovery.actions, of: recovery.ran))
            }
            if !recovery.unclear.isEmpty {
                row("questionmark.circle.fill", AcornColor.amber, String(localized: "May have taken effect"), recovery.unclear)
            }
            if recovery.canRetry {
                Text(recovery.unclear.isEmpty ? "\(name) does not do this again when it goes on." : "\(name) checks this first when it goes on.")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    /// The last few, newest last, with a word for those left out.
    private func lines(_ actions: [String], of count: Int) -> [String] {
        let last = Array(actions.suffix(3))
        return count > last.count && !last.isEmpty ? [String(localized: "… and \((count - last.count).formatted()) before")] + last : last
    }

    private func row(_ symbol: String, _ tint: Color, _ title: String, _ lines: [String]) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Image(systemName: symbol).font(.system(size: 11)).foregroundStyle(tint).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.ink)
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    Text(line).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2).truncationMode(.middle)
                }
            }
        }
        .accessibilityElement(children: .combine)
    }
}
