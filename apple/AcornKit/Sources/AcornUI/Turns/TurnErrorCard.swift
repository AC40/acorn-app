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
    @Environment(\.threadGroup) private var group
    @Environment(\.threadSide) private var side
    @Environment(\.threadLastUserSeq) private var lastUserSeq
    @State private var working = false
    @State private var error: AcornError?
    @State private var signingIn: AgentInfo?
    @State private var addingKey: AgentsAndKeysView.ProviderEditRequest?

    private var bot: Bot? { store.bot(recovery.botId ?? side?.botId) }
    private var name: String { bot?.name ?? "The bot" }
    /// Inside a sentence.
    private var midName: String { bot?.name.isolated ?? "the bot" }
    /// The user has written something since: nothing here is urgent.
    private var isPast: Bool { recovery.state == .open && lastUserSeq > item.seq }
    /// The bot has another brain now than the one that failed.
    private var hasNewBrain: Bool { bot.map { $0.brain != recovery.brain } ?? false }

    var body: some View {
        Group {
            if recovery.state == .resumed { resumed } else { card }
        }
        .contextMenu { menu }
        .sheet(item: $signingIn) { AgentSignInSheet(agent: $0) }
        .sheet(item: $addingKey) { ProviderKeySheet(id: $0.id, kind: $0.kind, existing: $0.existing) }
        // Agents and keys are only loaded where they are shown.
        .task {
            if recovery.state == .open, [.signedOut, .key, .notInstalled].contains(recovery.cause), store.agents.isEmpty || store.providers.isEmpty {
                await store.refreshAgents()
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("turn.error")
    }

    // MARK: States

    /// Taken up later: one quiet line.
    private var resumed: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Image(systemName: "arrow.turn.down.right").foregroundStyle(AcornColor.inkTertiary).accessibilityHidden(true)
            Text("\(headline)\(headline.last.map { ".!?…".contains($0) } == true ? "" : ".") \(name) went on after that.").foregroundStyle(AcornColor.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .font(.acornCaption)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 2)
    }

    private var card: some View {
        HStack(alignment: .top, spacing: Space.s) {
            Image(systemName: look.symbol).font(.system(size: 13, weight: .semibold)).foregroundStyle(look.tint)
                .frame(width: textScaled(18)).padding(.top, 1)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 10) {
                VStack(alignment: .leading, spacing: 3) {
                    Text(headline).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("error.message")
                    if headline != message {
                        Text(message).font(.acornMono).foregroundStyle(AcornColor.inkSecondary).lineLimit(6)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if recovery.cause == .limit { LimitLine(recovery: recovery) }
                    if let advice {
                        Text(LocalizedStringKey(advice)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if let note = recovery.note, !note.isEmpty {
                        Text(note).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .textSelection(.enabled)
                if !isPast {
                    if recovery.ran > 0 || !recovery.unclear.isEmpty { WorkSoFar(recovery: recovery, name: name) }
                    if let error { ErrorMessageView(error) }
                    controls
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(Space.m)
        .acornSurface(look.tint.opacity(0.08), radius: Radius.m, stroke: look.tint.opacity(0.22))
    }

    @ViewBuilder private var controls: some View {
        if recovery.state == .queued {
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text("Goes on as soon as \(midName) is free.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                Spacer(minLength: 0)
                Button("Don’t Go On") { run { try await $0.setAutoResume(item, false) } }.buttonStyle(.acornSecondary(small: true))
            }
        } else {
            if recovery.cause == .limit, recovery.canRetry, recovery.resetsAt != nil, !hasNewBrain {
                Toggle(isOn: Binding(get: { recovery.state == .waiting }, set: { on in run { try await $0.setAutoResume(item, on) } })) {
                    Text("Go on by itself when the limit resets").font(.acornCallout).foregroundStyle(AcornColor.ink)
                }
                .toggleStyle(.switch).tint(AcornColor.moss)
                #if os(macOS)
                .controlSize(.small)
                #endif
                .disabled(working)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityIdentifier("turn.auto")
            }
            FlowLayout(spacing: 8) { buttons }
        }
    }

    // MARK: Buttons

    /// What helps first, then the rest.
    private enum Step: Hashable { case signIn, key, install, brain, goOn }

    private var steps: [Step] {
        var list: [Step] = []
        if hasNewBrain || isFixed {
            list = [.goOn, .brain]
        } else {
            switch recovery.cause {
            case .signedOut: list = [recovery.source.isAgent ? .signIn : .key, .brain, .goOn]
            case .key: list = [.key, .brain, .goOn]
            case .notInstalled: list = [.install, .brain]
            case .model: list = [.brain, .goOn]
            case .limit: list = [.brain, .goOn]
            case .down, .unknown: list = [.goOn, .brain]
            case .interrupted: list = [.goOn]
            }
        }
        return list.filter { $0 != .goOn || recovery.canRetry }
    }

    @ViewBuilder private var buttons: some View {
        ForEach(Array(steps.enumerated()), id: \.element) { i, step in
            Button { act(step) } label: {
                HStack(spacing: 5) {
                    if working, step == .goOn || step == .install { ProgressView().controlSize(.mini) }
                    Text(title(step))
                }
            }
            .modifier(StepStyle(primary: i == 0))
            .disabled(working || (step == .install && agent?.installing == true))
            .help(help(step))
            .accessibilityIdentifier("turn.\(step)")
        }
    }

    private struct StepStyle: ViewModifier {
        var primary: Bool
        func body(content: Content) -> some View {
            if primary { content.buttonStyle(.acornPrimary(small: true)) } else { content.buttonStyle(.acornSecondary(small: true)) }
        }
    }

    private func title(_ step: Step) -> String {
        switch step {
        case .signIn: "Sign In…"
        case .key: provider?.configured == false ? "Add Key…" : "Change Key…"
        case .install: agent?.installing == true ? "Installing…" : "Install \(recovery.source.name)"
        case .brain: recovery.cause == .model ? "Choose Another Model…" : "Change Brain…"
        case .goOn: tooEarly ? "Try Now" : goesOn ? "Continue" : "Try Again"
        }
    }

    private func help(_ step: Step) -> String {
        switch step {
        case .goOn where goesOn: "\(name) goes on where it stopped. What is done is not done again."
        case .goOn: "\(name) answers your message now"
        default: ""
        }
    }

    /// The limit has not started again yet.
    private var tooEarly: Bool { recovery.cause == .limit && !hasNewBrain && (recovery.resetsAt.map { $0 > Date() } ?? false) }

    /// Part of the work is there: it goes on, it does not start again.
    private var goesOn: Bool { recovery.cause == .interrupted || recovery.ran > 0 || !recovery.unclear.isEmpty }

    private func act(_ step: Step) {
        Haptics.tap()
        switch step {
        case .signIn:
            if let agent { signingIn = agent } else {
                run { store in
                    await store.refreshAgents()
                    guard let a = store.agents.first(where: { $0.id == recovery.source.id }) else {
                        throw AcornError(code: "agent", message: "\(recovery.source.name) is not on the server any more.", hint: "Choose another brain.")
                    }
                    signingIn = a
                }
            }
        case .key:
            addingKey = .init(id: recovery.source.id, kind: provider?.kind ?? ProviderKind(rawValue: recovery.source.id) ?? .openaiCompatible, existing: provider)
        case .install: run { try await $0.installAgent(recovery.source.id) }
        case .brain: changeBrain()
        case .goOn: run { try await $0.retry(item) }
        }
    }

    /// The picker at the message field, or the bot's settings where the
    /// field has none (a group, a side question).
    private func changeBrain() {
        guard let bot else { return }
        if group == nil, side == nil { app.showsBrainPickerFor = bot.id } else { app.botSettings = .init(botId: bot.id, section: .brain) }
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
            Button(goesOn ? "Continue" : "Try Again", systemImage: "arrow.clockwise") { act(.goOn) }
        }
        if bot != nil { Button("Change Brain…", systemImage: "brain") { changeBrain() } }
        Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy([message, data.hint].compactMap { $0 }.joined(separator: "\n")) }
    }

    // MARK: Words

    private var agent: AgentInfo? { recovery.source.isAgent ? store.agents.first { $0.id == recovery.source.id } : nil }
    private var provider: ProviderInfo? { recovery.source.isAgent ? nil : store.providers.first { $0.id == recovery.source.id } }

    /// The cause is gone: signed in or installed since.
    private var isFixed: Bool {
        switch recovery.cause {
        case .signedOut: agent?.auth == .ok
        case .notInstalled: agent?.ready == true
        default: false
        }
    }

    private var message: String { item.text ?? "Something went wrong." }

    /// Plain words over what a program answered.
    private var headline: String {
        guard message.isRawError else { return message }
        let source = recovery.source.name.isEmpty ? "The brain" : recovery.source.name
        return switch recovery.cause {
        case .signedOut: "\(source) is signed out."
        case .key: "\(source) did not accept the key."
        case .limit: "\(source) has reached its limit."
        case .notInstalled: "\(source) is not installed."
        case .interrupted: "This was interrupted."
        default: "\(source) answered with an error."
        }
    }

    /// What to do, or what the brain said about it.
    private var advice: String? {
        if hasNewBrain, let brain = bot?.brain {
            return "\(name) now runs on \([store.sourceName(for: brain), store.modelName(for: brain)].compactMap { $0 }.joined(separator: " "))."
        }
        switch recovery.cause {
        case .signedOut: return isFixed ? "\(recovery.source.name) is signed in again." : "Sign in, then \(midName) can go on with this."
        case .key: return "\(provider?.configured == false ? "Add a key" : "Check the key"), then \(midName) can go on with this."
        case .notInstalled: return isFixed ? "\(recovery.source.name) is ready." : nil
        case .limit: 
            guard recovery.resetsAt == nil else { return nil }
            return recovery.source.isAgent ? "\(recovery.source.name) does not say when it starts again. Try later, or change the brain." : hint
        case .interrupted: return nil
        default: return hint
        }
    }

    /// The server's hint, without the note that has its own line here.
    private var hint: String? {
        guard var text = data.hint else { return nil }
        if let note = recovery.note, text.hasPrefix(note) { text = text.dropFirst(note.count).trimmingCharacters(in: .whitespaces) }
        return text.isEmpty ? nil : text
    }

    private var look: (symbol: String, tint: Color) {
        switch recovery.cause {
        case .limit: ("hourglass", AcornColor.amber)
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
            return resumes <= now ? "The limit started again. It goes on in a moment." : "Goes on by itself \(LimitTime.at(resumes, now: now))."
        }
        return resets <= now ? "The limit has started again." : "Starts again \(LimitTime.at(resets, now: now)) (\(LimitTime.left(until: resets, now: now)))."
    }
}

/// The words for the time a limit starts again.
enum LimitTime {
    /// "at 14:36", "tomorrow at 09:00", "on Thu 24 Dec at 09:00".
    static func at(_ date: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        let time = date.formatted(date: .omitted, time: .shortened)
        if calendar.isDate(date, inSameDayAs: now) { return "at \(time)" }
        if let next = calendar.date(byAdding: .day, value: 1, to: now), calendar.isDate(date, inSameDayAs: next) { return "tomorrow at \(time)" }
        return "on \(date.formatted(.dateTime.weekday(.abbreviated).day().month(.abbreviated))) at \(time)"
    }

    /// "in 12 min", "in 2 h 5 min", "in 3 days".
    static func left(until date: Date, now: Date = Date()) -> String {
        let minutes = max(1, Int((date.timeIntervalSince(now) / 60).rounded(.up)))
        if minutes < 60 { return "in \(minutes) min" }
        if minutes < 24 * 60 { return minutes % 60 == 0 ? "in \(minutes / 60) h" : "in \(minutes / 60) h \(minutes % 60) min" }
        let days = Int((Double(minutes) / 1440).rounded())
        return days == 1 ? "in 1 day" : "in \(days) days"
    }
}

/// The actions that ran before the turn ended, and those nobody knows about.
private struct WorkSoFar: View {
    var recovery: Recovery
    var name: String

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if recovery.ran > 0 {
                row("checkmark.circle.fill", AcornColor.moss, recovery.ran == 1 ? "Already done" : "\(recovery.ran.counted("action")) already done", lines(recovery.actions, of: recovery.ran))
            }
            if !recovery.unclear.isEmpty {
                row("questionmark.circle.fill", AcornColor.amber, "May have taken effect", recovery.unclear)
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
        return count > last.count && !last.isEmpty ? ["… and \((count - last.count).formatted()) before"] + last : last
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
