import SwiftUI
import AuthenticationServices

// Cards around routines in a bot's thread: a sign-in that expired, a routine
// the bot suggests, and a routine that missed runs, paused itself or ended.
// Once answered, each is one quiet line.

/// The shape the three share: a symbol, a small line on top, a title, more
/// content and buttons.
private struct RoutineCardFrame<Content: View, Actions: View>: View {
    var symbol: String
    var tint: Color
    var line: String
    var title: String
    var date: Date
    @ViewBuilder var content: Content
    @ViewBuilder var actions: Actions

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                SymbolTile(symbol, tint: tint)
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(line).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                        Spacer(minLength: 0)
                        RelativeTime(date).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                    }
                    Text(title).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
                }
            }
            content
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) { actions; Spacer(minLength: 0) }
                VStack(alignment: .leading, spacing: 8) { actions }
            }
        }
        .padding(12)
        .acornSurface(stroke: tint.opacity(0.45), lineWidth: 1.2)
        .padding(.leading, ThreadMetrics.contentInset)
        .accessibilityElement(children: .contain)
    }
}

/// An answered card: one line, like an allowed approval. A tap opens the
/// routine when there is one.
private struct RoutineCardLine: View {
    var symbol: String
    var tint: Color
    var text: String
    var routineId: String?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        let opens = routineId.flatMap { id in store.routines.contains { $0.id == id } ? id : nil }
        Button { if let opens { app.routineSheet = .detail(opens) } } label: {
            HStack(spacing: 6) {
                Image(systemName: symbol).font(.system(size: 9, weight: .bold)).foregroundStyle(tint)
                Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2).multilineTextAlignment(.leading)
                if opens != nil {
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .allowsHitTesting(opens != nil)
        .padding(.leading, ThreadMetrics.contentInset)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityHint(opens == nil ? "" : "Opens the routine")
    }
}

// MARK: - Sign in again

struct SignInCard: View {
    var item: Item
    var data: SignInCardData
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(\.webAuthenticationSession) private var webAuth
    @State private var busy = false
    @State private var error: AcornError?

    private var name: String { data.connectionName.isEmpty ? "the connection" : data.connectionName }

    var body: some View {
        switch data.state {
        case .waiting: card
        case .done:
            RoutineCardLine(symbol: "checkmark", tint: AcornColor.moss,
                            text: "Signed in to \(name) again" + (data.resumed ? (data.routineName.map { " · \($0) runs again" } ?? " · \(bot.name.isolated) goes on") : ""),
                            routineId: data.routineId)
        case .dismissed:
            RoutineCardLine(symbol: "minus", tint: AcornColor.inkTertiary, text: "\(bot.name) went on without \(name)", routineId: data.routineId)
        }
    }

    private var card: some View {
        RoutineCardFrame(symbol: "person.badge.key.fill", tint: AcornColor.amber,
                         line: data.routineName ?? "\(bot.name) needs you", title: "Sign in to \(name) again", date: item.createdAt) {
            Text(explanation).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            if let error { ErrorMessageView(error) }
        } actions: {
            Button { signIn() } label: { Label(busy ? "Signing In…" : "Sign In", systemImage: "arrow.up.forward.app") }
                .buttonStyle(.acornPrimary(small: true)).disabled(busy)
            Button("Not Now") { dismiss() }.buttonStyle(.acornSecondary(small: true)).disabled(busy)
        }
    }

    private var explanation: String {
        let expired = "Your sign-in has expired."
        if !data.paused { return expired + " \(bot.name) waits a few minutes for you and then goes on without it." }
        if let routine = data.routineName { return expired + " The run ended without it. Once you sign in, \(routine) runs again." }
        return expired + " \(bot.name) went on without it. Once you sign in, \(bot.name) picks the work up again."
    }

    private func signIn() {
        busy = true
        Task {
            do {
                try await ConnectionSignIn.run(data.connectionId, store: store, webAuth: webAuth)
                Haptics.success()
                error = nil
            } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin {
                // The user closed the page: the card stays.
            } catch {
                self.error = AcornError.from(error)
            }
            busy = false
        }
    }

    private func dismiss() {
        busy = true
        Task {
            do { try await store.dismissSignIn(item) } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }
}

// MARK: - Suggestion

struct RoutineSuggestionCard: View {
    var item: Item
    var data: RoutineSuggestionData
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var busy = false
    @State private var showsAll = false
    @State private var error: AcornError?

    var body: some View {
        switch data.state {
        case .open: card
        case .added:
            RoutineCardLine(symbol: "checkmark", tint: AcornColor.moss, text: "Added the routine \(data.routine.name)", routineId: data.routineId)
        case .dismissed:
            RoutineCardLine(symbol: "minus", tint: AcornColor.inkTertiary, text: "Not added: \(data.routine.name)", routineId: nil)
        }
    }

    private var card: some View {
        let r = data.routine
        return RoutineCardFrame(symbol: "clock.arrow.circlepath", tint: AcornColor.sky, line: "\(bot.name.isolated) suggests a routine", title: r.name, date: item.createdAt) {
            VStack(alignment: .leading, spacing: 8) {
                Label(([data.whenText] + words).filter { !$0.isEmpty }.joined(separator: " · "), systemImage: r.triggers?.first?.type.symbol ?? "calendar.badge.clock")
                    .font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                    .fixedSize(horizontal: false, vertical: true)
                if let reason = data.reason, !reason.isEmpty {
                    Text(reason).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
                VStack(alignment: .leading, spacing: 4) {
                    Text(r.prompt).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .lineLimit(showsAll ? nil : 4).fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                    if isLong {
                        Button(showsAll ? "Show Less" : "Show All") { Motion.toggle(opening: !showsAll) { showsAll.toggle() } }
                            .buttonStyle(.acornLink)
                    }
                }
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .acornSurface(AcornColor.sunken.opacity(0.6), radius: Radius.m)
                // Adding the routine allows its command: it shows in full.
                ForEach(Array(commands.enumerated()), id: \.offset) { _, command in
                    CodeBlockView(code: command, language: "sh", label: "Command it watches", maxHeight: 220, wraps: true)
                }
                if let error { ErrorMessageView(error) }
            }
        } actions: {
            Button("Add") { add() }.buttonStyle(.acornPrimary(small: true)).disabled(busy)
            Button("Edit…") { app.routineSheet = .suggestion(item) }.buttonStyle(.acornSecondary(small: true)).disabled(busy)
            Button("No Thanks") { dismiss() }.buttonStyle(.acornSecondary(small: true)).disabled(busy)
        }
    }

    private var isLong: Bool { data.routine.prompt.count > 260 || data.routine.prompt.filter { $0 == "\n" }.count >= 4 }
    private var commands: [String] { (data.routine.triggers ?? []).compactMap { $0.watch?.source.command } }

    private var words: [String] {
        let o = data.routine.options
        var parts: [String] = []
        if let b = o.brain { parts.append(store.modelName(for: b) ?? store.sourceName(for: b)) }
        if o.beside { parts.append("beside the chat") }
        if let end = o.endsAt { parts.append("until " + end.formatted(date: .abbreviated, time: .omitted)) }
        if o.maxRuns > 0 { parts.append(o.maxRuns == 1 ? "one run" : "\(o.maxRuns) runs") }
        return parts
    }

    private func add() {
        busy = true
        Task {
            do { try await store.addSuggestion(item); Haptics.success() } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }

    private func dismiss() {
        busy = true
        Task {
            do { try await store.dismissSuggestion(item) } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }
}

// MARK: - Notice

struct RoutineNoticeCard: View {
    var item: Item
    var data: RoutineNoticeData
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var busy = false
    @State private var error: AcornError?

    var body: some View {
        let routine = store.routines.first { $0.id == data.routineId }
        switch data.event {
        case .paused where routine.map(stillPaused) == true: paused(routine!)
        case .missed where routine?.missedRuns.map({ $0.itemId == nil || $0.itemId == item.id }) == true: missed(routine!)
        case .ended:
            RoutineCardLine(symbol: "flag.checkered", tint: AcornColor.inkTertiary, text: item.text ?? "\(data.routineName) ended", routineId: data.routineId)
        default:
            // Taken care of, or the routine is gone.
            RoutineCardLine(symbol: data.event == .paused ? "pause" : "clock", tint: AcornColor.inkTertiary,
                            text: item.text ?? data.routineName, routineId: data.routineId)
        }
    }

    private func stillPaused(_ r: Routine) -> Bool {
        r.triggers.contains { $0.paused && $0.pausedReason != nil && ($0.state?.pausedItemId == nil || $0.state?.pausedItemId == item.id) && (data.triggerId == nil || $0.id == data.triggerId) }
    }

    private func paused(_ r: Routine) -> some View {
        RoutineCardFrame(symbol: "pause.fill", tint: AcornColor.rust, line: r.name, title: "Paused after failed runs", date: item.createdAt) {
            VStack(alignment: .leading, spacing: 8) {
                if let reason = data.reason, !reason.isEmpty {
                    Text("The last error: \(reason)").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(6)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                }
                if let error { ErrorMessageView(error) }
            }
        } actions: {
            Button("Resume") { act { try await store.resume(r, trigger: data.triggerId) } }.buttonStyle(.acornPrimary(small: true)).disabled(busy)
            open(r)
        }
    }

    private func missed(_ r: Routine) -> some View {
        RoutineCardFrame(symbol: "clock.badge.exclamationmark.fill", tint: AcornColor.amber, line: r.name,
                         title: r.missedText ?? "Missed a run", date: item.createdAt) {
            VStack(alignment: .leading, spacing: 8) {
                Text("The server was off at that time.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                if let error { ErrorMessageView(error) }
            }
        } actions: {
            Button { act { try await store.runRoutine(r.id) } } label: { Label("Run Now", systemImage: "play.fill") }
                .buttonStyle(.acornPrimary(small: true)).disabled(busy || r.running)
            open(r)
        }
    }

    private func open(_ r: Routine) -> some View {
        Button("Open Routine") { app.routineSheet = .detail(r.id) }.buttonStyle(.acornSecondary(small: true))
    }

    private func act(_ work: @escaping @MainActor () async throws -> Void) {
        busy = true
        Task {
            do { try await work(); Haptics.success(); error = nil } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }
}
