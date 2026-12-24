import SwiftUI

/// One routine: its triggers (webhook address and key, watch status) and
/// its run history, newest first. Live over `routine.updated` and `routine.run`.
struct RoutineDetail: View {
    var routineId: String
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var editing = false
    @State private var copying = false
    @State private var starting = false
    @State private var error: AcornError?

    var body: some View {
        let routine = store.routines.first { $0.id == routineId }
        SheetScaffold("Routine", size: CGSize(width: 580, height: 720), cancelTitle: nil,
                      confirm: SheetConfirm("Done") { dismiss() }) {
            if let r = routine {
                Form {
                    header(r)
                    if let error { Section { ErrorMessageView(error) } }
                    Section("Triggers") {
                        if r.triggers.isEmpty {
                            Text("No triggers. The routine runs only when you start it.").foregroundStyle(AcornColor.inkSecondary)
                        }
                        ForEach(r.triggers) { t in
                            TriggerStatusView(routine: r, trigger: t)
                        }
                    }
                    RoutineReportsSection(routine: r)
                    RunHistorySection(routine: r) { run in
                        app.open(run: run, botId: r.botId)
                        dismiss()
                    }
                }
                .formStyle(.acornPage)
            } else {
                EmptyStateView(symbol: "clock.arrow.circlepath", title: "Routine deleted", message: "This routine is no longer there.") {}
            }
        }
        // Again when the routine changes: runs of a time without a connection
        // come with no event of their own.
        .task(id: [routine?.nextRunAt, routine?.lastRunAt]) { await store.refreshRuns(routineId) }
        .sheet(isPresented: $editing) {
            if let r = routine { RoutineEditor(routine: r, botId: r.botId) }
        }
        .sheet(isPresented: $copying) {
            if let r = routine { RoutineEditor(routine: nil, botId: r.botId, draft: r.copy()) }
        }
    }

    @ViewBuilder private func header(_ r: Routine) -> some View {
        Section {
            HStack(spacing: 12) {
                if let bot = store.bot(r.botId) {
                    BlobView(avatar: bot.avatar, animated: false).frame(width: 36, height: 36)
                }
                VStack(alignment: .leading, spacing: 2) {
                    Text(r.name).font(.acornTitle).foregroundStyle(AcornColor.ink)
                    Text(store.bot(r.botId)?.name ?? "").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
                Spacer()
                Toggle("Enabled", isOn: Binding(get: { r.enabled }, set: { v in Task { await store.setRoutineEnabled(r, v) } }))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .tint(AcornColor.moss)
                    .accessibilityLabel("\(r.name) enabled")
            }
            Text(r.prompt).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(5).textSelection(.enabled)
            let words = r.optionWords { store.modelName(for: $0) ?? store.sourceName(for: $0) }
            if !words.isEmpty {
                Label(words.joined(separator: " · "), systemImage: "slider.horizontal.3").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            if let ended = r.endedText {
                Label(ended + (r.endedReason == .date ? ". Choose a later day under Edit to start it again." : ". Turn it on to start again."), systemImage: "flag.checkered")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            } else if let missed = r.missedText, r.pausedText == nil {
                Label { Text(missed) } icon: { Image(systemName: "clock.badge.exclamationmark").foregroundStyle(AcornColor.amber) }
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            // With larger text on a phone the words stay and the symbols go.
            ViewThatFits(in: .horizontal) {
                actions(r, symbols: true)
                actions(r, symbols: false)
                actions(r, symbols: false, stacked: true)
            }
        }
    }

    private func actions(_ r: Routine, symbols: Bool, stacked: Bool = false) -> some View {
        let layout = stacked ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8)) : AnyLayout(HStackLayout(spacing: 10))
        return layout {
            Button {
                starting = true
                Task {
                    do { try await store.runRoutine(r.id); Haptics.success() } catch { self.error = AcornError.from(error) }
                    starting = false
                }
            } label: {
                Label(r.running ? "Running" : "Run Now", systemImage: "play.fill").labelStyle(FormButtonLabelStyle(symbol: symbols))
            }
            .buttonStyle(.acornPrimary(small: true))
            .disabled(starting || r.running)
            Button { editing = true } label: { Label("Edit", systemImage: "pencil").labelStyle(FormButtonLabelStyle(symbol: symbols)) }
                .buttonStyle(.acornSecondary(small: true))
            Button { copying = true } label: { Label("Duplicate", systemImage: "plus.square.on.square").labelStyle(FormButtonLabelStyle(symbol: symbols)) }
                .buttonStyle(.acornSecondary(small: true))
            if !stacked { Spacer(minLength: 0) }
        }
    }
}

/// A label in a button of a form row: the row's own style leaves a wide gap
/// between symbol and words, and breaks the words on an iPhone.
private struct FormButtonLabelStyle: LabelStyle {
    var symbol: Bool

    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 6) {
            if symbol { configuration.icon }
            configuration.title.lineLimit(1).fixedSize()
        }
    }
}

// MARK: - Triggers

/// A trigger in words with what it needs: the next run of a schedule, the
/// address and key of a webhook, the last check of a watch.
struct TriggerStatusView: View {
    var routine: Routine
    var trigger: RoutineTrigger
    @Environment(AcornStore.self) private var store
    @State private var busy = false
    @State private var error: AcornError?

    private func resume() {
        busy = true
        Task {
            do { try await store.resume(routine, trigger: trigger.id); error = nil; Haptics.success() } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: trigger.event?.app?.symbol ?? trigger.watch?.source.kind.symbol ?? trigger.type.symbol)
                    .foregroundStyle(AcornColor.sky)
                    .frame(width: textScaled(20))
                Text(trigger.text).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(2)
                Spacer()
                if trigger.paused { Chip("paused", tint: trigger.pausedReason == nil ? nil : AcornColor.rust).fixedSize() }
            }
            switch trigger.type {
            case .schedule:
                if routine.enabled, !trigger.paused, let next = trigger.state?.nextRunAt {
                    caption(RoutineTiming.next(next).capitalizedFirst)
                }
                if let reason = trigger.pausedReason {
                    Text(reason).font(.acornCaption).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true)
                    Button { resume() } label: { Label("Resume", systemImage: "play") }
                        .buttonStyle(.acornSecondary(small: true)).disabled(busy)
                }
                if let error { Text(error.message).font(.acornCaption).foregroundStyle(AcornColor.rust) }
            case .webhook:
                if let info = trigger.webhook { WebhookPanel(routine: routine, triggerId: trigger.id, info: info) }
            case .watch:
                WatchStatus(routine: routine, trigger: trigger)
            case .event:
                if let e = trigger.event { EventStatus(routine: routine, trigger: trigger, event: e) }
            case .unknown:
                EmptyView()
            }
        }
        .padding(.vertical, 2)
    }

    private func caption(_ text: String) -> some View {
        Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
    }
}

/// Address, key (hidden until asked for), a curl example, each with Copy,
/// and "New Key".
struct WebhookPanel: View {
    var routine: Routine
    var triggerId: String
    var info: WebhookInfo
    @Environment(AcornStore.self) private var store
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var key: String?
    @State private var shown = false
    @State private var copied: String?
    @State private var busy = false
    @State private var confirmNewKey = false
    @State private var error: AcornError?

    var body: some View {
        let url = store.webhookURL(info)
        VStack(alignment: .leading, spacing: 10) {
            field("URL", value: url, copyID: "url") { Clipboard.copy(url); mark("url") }
            field("Key", value: shown ? (key ?? info.keyHint) : info.keyHint, copyID: "key",
                  extra: AnyView(Button(shown ? "Hide" : "Show") {
                      if shown { withAnimation(Motion.gentle(Motion.quick)) { shown = false } } else {
                          Task { if await loadKey() != nil { withAnimation(Motion.gentle(Motion.quick)) { shown = true } } }
                      }
                  }
                  .buttonStyle(.borderless)
                  .font(.acornCaption.weight(.medium)))) {
                Task { if let k = await loadKey() { Clipboard.copy(k); mark("key") } }
            }
            VStack(alignment: .leading, spacing: 4) {
                HStack {
                    Text("Example").font(.acornMicro.weight(.semibold)).foregroundStyle(AcornColor.inkTertiary)
                    Spacer()
                    copyButton("curl") {
                        Task { if let k = await loadKey() { Clipboard.copy(Self.curl(url: url, key: k)); mark("curl") } }
                    }
                }
                Text(Self.curl(url: url, key: shown ? (key ?? info.keyHint) : info.keyHint))
                    .font(.acornMono).foregroundStyle(AcornColor.inkSecondary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(AcornColor.sunken, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
            }
            HStack(spacing: 10) {
                Button { confirmNewKey = true } label: { Label("New Key", systemImage: "key") }
                    .buttonStyle(.acornSecondary(small: true))
                    .disabled(busy)
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                if info.signed {
                    Label("Signed requests on", systemImage: "checkmark.seal").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
            }
            if let error { Text(error.message).font(.acornCaption).foregroundStyle(AcornColor.rust) }
        }
        .confirmationDialog("Make a new key?", isPresented: $confirmNewKey, titleVisibility: .visible) {
            Button("New Key", role: .destructive) { newKey() }
        } message: {
            Text("The old key stops working at once. Apps that use it get an error until you give them the new one.")
        }
    }

    static func curl(url: String, key: String) -> String {
        "curl -X POST '\(url)' \\\n  -H 'Authorization: Bearer \(key)' \\\n  -H 'Content-Type: application/json' \\\n  -d '{\"text\": \"Hello\"}'"
    }

    private func field(_ label: String, value: String, copyID: String, extra: AnyView? = nil, copy: @escaping () -> Void) -> some View {
        let name = Text(label).font(.acornMicro.weight(.semibold)).foregroundStyle(AcornColor.inkTertiary)
        let words = Text(value).font(.acornMono).foregroundStyle(AcornColor.ink).truncationMode(.middle).contentTransition(.opacity)
        return Group {
            if typeSize.isAccessibilitySize {
                VStack(alignment: .leading, spacing: 4) {
                    name
                    words.lineLimit(5)
                    HStack(spacing: 8) {
                        if let extra { extra }
                        copyButton(copyID, action: copy)
                    }
                }
            } else {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    name.frame(width: textScaled(34), alignment: .leading)
                    words.lineLimit(2)
                    Spacer(minLength: 4)
                    if let extra { extra }
                    copyButton(copyID, action: copy)
                }
            }
        }
    }

    private func copyButton(_ id: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: copied == id ? "checkmark" : "doc.on.doc")
                .contentTransition(.symbolEffect(.replace))
                .frame(width: textScaled(18))
        }
        .buttonStyle(.borderless)
        .help("Copy")
        .accessibilityLabel(copied == id ? "Copied" : "Copy")
    }

    private func mark(_ id: String) {
        Haptics.success()
        withAnimation(Motion.gentle(Motion.quick)) { copied = id }
        Task {
            try? await Task.sleep(for: .seconds(1.5))
            if copied == id { withAnimation(Motion.gentle(Motion.quick)) { copied = nil } }
        }
    }

    /// Fetched only when the user asks to see or copy it.
    private func loadKey() async -> String? {
        if let key { return key }
        do {
            let k = try await store.webhookSecrets(routineId: routine.id, triggerId: triggerId).key
            key = k
            error = nil
            return k
        } catch {
            self.error = AcornError.from(error)
            return nil
        }
    }

    private func newKey() {
        busy = true
        Task {
            do {
                key = try await store.newWebhookKey(routineId: routine.id, triggerId: triggerId)
                error = nil
                withAnimation(Motion.gentle(Motion.quick)) { shown = true }
                Haptics.success()
            } catch {
                self.error = AcornError.from(error)
            }
            busy = false
        }
    }
}

/// Last check, last change, the last error, and why a watch paused itself.
struct WatchStatus: View {
    var routine: Routine
    var trigger: RoutineTrigger
    @Environment(AcornStore.self) private var store
    @State private var checking = false
    @State private var error: AcornError?

    var body: some View {
        let state = trigger.state
        VStack(alignment: .leading, spacing: 6) {
            Text(lines(state).joined(separator: " · ").capitalizedFirst).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            if let reason = state?.pausedReason {
                Text(reason).font(.acornCaption).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true)
            } else if let e = state?.lastError {
                Text("Last check failed: \(e)").font(.acornCaption).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true)
            }
            if let error { Text(error.message).font(.acornCaption).foregroundStyle(AcornColor.rust) }
            HStack(spacing: 10) {
                if trigger.paused {
                    Button { resume() } label: { Label("Resume", systemImage: "play") }
                        .buttonStyle(.acornSecondary(small: true))
                }
                Button { check() } label: { Label("Check Now", systemImage: "arrow.clockwise") }
                    .buttonStyle(.acornSecondary(small: true))
                    .disabled(checking)
                if checking { ProgressView().controlSize(.small).transition(.opacity) }
            }
        }
    }

    private func lines(_ state: TriggerState?) -> [String] {
        var parts: [String] = []
        if let w = trigger.watch { parts.append("Every " + TriggerFields.minutes(w.everySeconds / 60)) }
        if let at = state?.lastCheckAt {
            parts.append("checked " + at.formatted(.relative(presentation: .named)))
        } else {
            parts.append("not checked yet")
        }
        if let at = state?.lastChangeAt { parts.append("last change " + at.formatted(.relative(presentation: .named))) }
        return parts
    }

    /// Asks for a check now; the result comes back with `routine.updated`.
    private func check() {
        let before = trigger.state?.lastCheckAt
        withAnimation(Motion.gentle(Motion.quick)) { checking = true }
        Task {
            do {
                try await store.checkWatch(routineId: routine.id, triggerId: trigger.id)
                error = nil
                for _ in 0..<60 {
                    let now = store.routines.first { $0.id == routine.id }?.triggers.first { $0.id == trigger.id }?.state?.lastCheckAt
                    if now != before { break }
                    try? await Task.sleep(for: .milliseconds(500))
                }
            } catch {
                self.error = AcornError.from(error)
            }
            withAnimation(Motion.gentle(Motion.quick)) { checking = false }
        }
    }

    private func resume() {
        Task {
            do { try await store.resume(routine, trigger: trigger.id); error = nil } catch { self.error = AcornError.from(error) }
        }
    }
}

// MARK: - Runs

/// The last 50 runs, newest first. Tapping a run opens its item in the thread.
struct RunHistorySection: View {
    var routine: Routine
    var open: (RoutineRun) -> Void
    @Environment(AcornStore.self) private var store

    var body: some View {
        let runs = store.runs(for: routine.id)
        Section {
            if let runs {
                if runs.isEmpty {
                    Text("No runs yet.").foregroundStyle(AcornColor.inkSecondary)
                }
                ForEach(runs) { run in
                    RunRow(run: run, routine: routine, open: open)
                }
            } else {
                HStack { Spacer(); ProgressView().controlSize(.small); Spacer() }
            }
        } header: {
            Text("Runs")
        } footer: {
            if let runs, runs.count >= 50 { Text("Only the last 50 runs are kept.") }
        }
        .animation(Motion.gentle(Motion.standard), value: runs?.map(\.id))
    }
}

/// Only a run that left something in the thread can be opened.
private struct OpensRun: ViewModifier {
    var open: (() -> Void)?
    /// The veil keeps the same distance from the group as elsewhere.
    #if os(macOS)
    static let veil: CGFloat = -6
    #else
    static let veil: CGFloat = 4
    #endif
    func body(content: Content) -> some View {
        if let open { content.opens(inset: OpensRun.veil, open) } else { content }
    }
}

struct RunRow: View {
    var run: RoutineRun
    var routine: Routine
    var open: (RoutineRun) -> Void
    @Environment(AcornStore.self) private var store
    @State private var stopping = false
    @State private var error: AcornError?

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            status.frame(width: textScaled(18)).padding(.top, 2)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(run.status.label).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                    Text(started).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                }
                Text(timing).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).monospacedDigit()
                if let reason = run.reason, !reason.isEmpty {
                    Text(reason).font(.acornCaption)
                        .foregroundStyle(run.status == .error ? AcornColor.rust : AcornColor.inkSecondary)
                        .lineLimit(3)
                }
                if let error { Text(error.message).font(.acornCaption).foregroundStyle(AcornColor.rust) }
            }
            Spacer(minLength: 6)
            if run.status == .running {
                Button { stop() } label: { Label("Stop", systemImage: "stop.fill") }
                    .buttonStyle(.acornSecondary(small: true))
                    .disabled(stopping)
            } else if run.itemId != nil {
                RowChevron().padding(.top, 4)
            }
        }
        .modifier(OpensRun(open: run.itemId == nil ? nil : { open(run) }))
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(run.itemId != nil ? .isButton : [])
        .accessibilityHint(run.itemId != nil ? "Shows the run in the thread" : "")
    }

    @ViewBuilder private var status: some View {
        switch run.status {
        case .running: ProgressView().controlSize(.mini)
        case .ok: Image(systemName: "checkmark.circle.fill").foregroundStyle(AcornColor.moss)
        case .error: Image(systemName: "xmark.octagon.fill").foregroundStyle(AcornColor.rust)
        case .skipped: Image(systemName: "forward.end.circle").foregroundStyle(AcornColor.inkTertiary)
        }
    }

    /// What started it: "Scheduled for 8:00", "Webhook · push · JSON, 2 KB",
    /// "Change found · 3 lines added", "Run by hand".
    var started: String {
        var parts: [String]
        switch run.trigger {
        case .schedule:
            if let at = run.scheduledFor {
                let time = Calendar.current.isDate(at, inSameDayAs: run.startedAt) ? at.formatted(date: .omitted, time: .shortened)
                    : at.formatted(date: .abbreviated, time: .shortened)
                parts = ["scheduled for \(time)"]
            } else {
                parts = ["scheduled"]
            }
        case .webhook: parts = ["webhook"]
        case .watch: parts = ["change found"]
        case .event: parts = []
        case .manual: parts = ["run by hand"]
        }
        if let d = run.detail, !d.isEmpty { parts.append(d) }
        return parts.isEmpty ? "event" : parts.joined(separator: " · ")
    }

    var timing: String {
        var s = run.startedAt.formatted(.dateTime.day().month(.abbreviated).hour().minute())
        if let d = run.duration, run.status != .skipped { s += " · " + Self.duration(d) }
        return s
    }

    static func duration(_ d: TimeInterval) -> String {
        let s = Int(d.rounded())
        if s < 60 { return "\(s) s" }
        if s < 3600 { return s % 60 == 0 ? "\(s / 60) min" : "\(s / 60) min \(s % 60) s" }
        return "\(s / 3600) h \(s % 3600 / 60) min"
    }

    private func stop() {
        stopping = true
        Task {
            do { try await store.stopRun(run); Haptics.success() } catch { self.error = AcornError.from(error) }
            stopping = false
        }
    }
}

extension RunStatus {
    var label: String {
        switch self {
        case .running: return "Running"
        case .ok: return "Succeeded"
        case .error: return "Failed"
        case .skipped: return "Skipped"
        }
    }
}

