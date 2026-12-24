import SwiftUI

/// A request that waits for the user: a permission, a question from
/// `ask_user`, or a secret a bot needs. Used in the thread, in the Inbox and
/// in the menu bar.
///
/// One sentence says what the bot wants, its own words say why, and only
/// what matters for a yes or no follows. The rest is one click away.
public struct ApprovalCard: View {
    public var request: ApprovalRequest
    public var compactWhenDone: Bool
    public var showsBot: Bool
    /// Inside a stack: no box and no headline, the row above has both.
    var embedded = false
    var onDecided: () -> Void = {}

    #if os(iOS)
    private static let noteButton: CGFloat = 40
    #else
    private static let noteButton: CGFloat = 26
    #endif

    enum Panel { case none, always, deny }

    @Environment(AcornStore.self) private var store
    @AppStorage(CustomShortcuts.key) private var keys = CustomShortcuts()
    @State private var panel = Panel.none
    @State private var busy = false
    @State private var error: AcornError?
    @State private var note = ""
    @State private var email: EmailEdit?
    @State private var showsInput = false
    @State private var decidedLocally: ApprovalState?
    @FocusState private var noteFocused: Bool

    public init(request: ApprovalRequest, compactWhenDone: Bool = false, showsBot: Bool = false) {
        self.request = request
        self.compactWhenDone = compactWhenDone
        self.showsBot = showsBot
    }

    init(embedded request: ApprovalRequest, onDecided: @escaping () -> Void) {
        self.init(request: request)
        embedded = true
        self.onDecided = onDecided
    }

    /// The live state (the inbox list drops decided requests).
    private var displayed: ApprovalRequest {
        var req = store.approvals.first { $0.id == request.id } ?? request
        if let s = decidedLocally, req.state == .pending { req.state = s }
        return req
    }

    public var body: some View {
        let req = displayed
        if req.isBlockedByCheck {
            BlockedApprovalCard(request: req, bot: botName(req), showsBot: showsBot)
        } else if req.state != .pending && compactWhenDone {
            ResolvedApprovalRow(request: req)
        } else if embedded {
            content(req)
        } else {
            VStack(alignment: .leading, spacing: 10) {
                headline(req)
                content(req)
            }
            .padding(12)
            .acornSurface(stroke: tint(req).opacity(0.45), lineWidth: 1.2)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Request from \(botName(req))")
        }
    }

    private func botName(_ req: ApprovalRequest) -> String { store.bot(req.botId)?.name ?? "A bot" }

    private func tint(_ req: ApprovalRequest) -> Color {
        req.isQuestion ? AcornColor.sky : req.isSecretRequest ? AcornColor.plum : AcornColor.amber
    }

    // MARK: What it says

    private func headline(_ req: ApprovalRequest) -> some View {
        HStack(alignment: .top, spacing: 10) {
            if showsBot, let bot = store.bot(req.botId) {
                BlobView(avatar: bot.avatar, animated: false).frame(width: 30, height: 30)
            } else {
                SymbolTile(req.isQuestion ? "questionmark.bubble.fill" : req.isSecretRequest ? "key.fill" : "hand.raised.fill", tint: tint(req))
            }
            VStack(alignment: .leading, spacing: 3) {
                ApprovalSentence(request: req, bot: botName(req))
                ApprovalReason(request: req)
            }
            .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
        }
    }

    @ViewBuilder private func content(_ req: ApprovalRequest) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            if req.isPermission {
                ApprovalWarnings(request: req)
                if let mail = req.editableEmail {
                    ApprovalEmailView(original: mail, from: req.emailFrom, edited: $email, canEdit: req.state == .pending && !busy)
                } else if !req.changes.isEmpty {
                    ApprovalChangesView(changes: req.changes)
                } else if req.kind == "apple" || req.kind == "mail" {
                    AppleRequestPreview(request: req)
                } else if let preview = req.extraPreview {
                    // Wrapped, also a command: nothing to allow may hide behind
                    // the right edge.
                    CodeBlockView(code: req.isCommand ? preview : ToolTitle.shortPath(preview),
                                  language: req.isCommand && req.tool != "computer_applescript" ? "sh" : nil, label: Self.previewLabel(req),
                                  maxHeight: 220, wraps: true)
                } else if !req.hasDetails, let input = req.input, !input.isNull {
                    CodeBlockView(code: input.prettyJSON, language: "json", label: "Details", maxHeight: 180)
                }
            }
            if req.state == .pending { ApprovalReviewNote(request: req).transition(.reveal) }
            if let error { ErrorMessageView(error) }
            if req.state == .pending {
                Group {
                    if req.isQuestion {
                        QuestionForm(request: req, busy: busy) { body in send(req, body) }
                    } else if req.isSecretRequest {
                        SecretRequestForm(request: req, bot: botName(req), busy: busy,
                                          save: { value, all in saveSecret(req, value, all) }, dismiss: { send(req, .init(.deny)) })
                    } else {
                        permissionActions(req)
                    }
                }
                .disabled(busy)
                footer(req)
            } else {
                Text(ApprovalWords.state(req)).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
            }
            if showsInput, let input = req.input, !input.isNull {
                CodeBlockView(code: input.prettyJSON, language: "json", label: ApprovalWords.toolName(req), maxHeight: 260)
                    .transition(.reveal)
            }
        }
    }

    /// What the preview of a request shows, by the kind of action.
    static func previewLabel(_ req: ApprovalRequest) -> String {
        if req.tool == "computer_applescript" { return "Script" }
        if req.isCommand { return "Command" }
        switch req.kind {
        case "edit", "read", "delete", "move", "search": return "File"
        case "fetch": return "Address"
        default: return "Details"
        }
    }

    /// Why Acorn asks, the raw input, and how long the card stays.
    private func footer(_ req: ApprovalRequest) -> some View {
        FlowLayout(spacing: 10) {
            ApprovalExpiryLabel(request: req)
            ApprovalBecauseLink(request: req)
            if req.isPermission, req.hasDetails, let input = req.input, !input.isNull {
                Button(showsInput ? "Hide input" : "Show input") { Motion.toggle(opening: !showsInput) { showsInput.toggle() } }
                    .buttonStyle(.plain)
                    .foregroundStyle(AcornColor.inkSecondary)
                    .help("What the tool gets, as it is")
                    .accessibilityHint("Shows what the tool gets, as it is")
            }
        }
        .font(.acornMicro)
        .foregroundStyle(AcornColor.inkTertiary)
    }

    // MARK: Yes and no

    @ViewBuilder private func permissionActions(_ req: ApprovalRequest) -> some View {
        switch panel {
        case .none:
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) { buttons(req); Spacer(minLength: 0) }
                HStack(spacing: 4) { buttons(req); Spacer(minLength: 0) }
                // Small phones and large text: yes on one line, no below it.
                FlowLayout(spacing: 8) { buttons(req) }
            }
        case .always:
            AlwaysAllowPanel(request: req, bot: botName(req), shortcut: keys.combo(for: .allowAlways)?.keyboardShortcut,
                             confirm: { scope in
                                 var body = ApprovalDecisionRequest(.allowAlways)
                                 body.scope = scope
                                 send(req, body)
                             }, back: { close() })
                .transition(.reveal)
        case .deny:
            denyPanel(req).transition(.reveal)
        }
    }

    @ViewBuilder private func buttons(_ req: ApprovalRequest) -> some View {
        let changed = email != nil
        Button {
            var body = ApprovalDecisionRequest(.allowOnce)
            body.email = email
            send(req, body)
        } label: {
            HStack(spacing: 5) {
                if busy { ProgressView().controlSize(.mini) }
                Text(changed ? "Allow With Your Changes" : req.isOutgoingText ? "Send" : "Allow Once")
            }
        }
        .buttonStyle(.acornPrimary(small: true))
        .keyboardShortcut(keys.combo(for: .approve)?.keyboardShortcut)
        .help(help("Allow once", .approve))
        // The changed mail is for this one time: a rule is about the
        // recipients the bot asked for.
        if req.canAlwaysAllow && req.offersAlways && !changed {
            Button("Always Allow…") {
                if req.ruleChoices.isEmpty { send(req, .init(.allowAlways)) } else { open(.always) }
            }
            .buttonStyle(.acornSecondary(small: true))
            .keyboardShortcut(keys.combo(for: .allowAlways)?.keyboardShortcut)
            .help(help("Choose what this bot may do without asking", .allowAlways))
        }
        HStack(spacing: 4) {
            Button("Deny") { send(req, .init(.deny)) }
                .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                .keyboardShortcut(keys.combo(for: .deny)?.keyboardShortcut)
                .help(help("Deny", .deny))
            Button { open(.deny) } label: { Image(systemName: "text.bubble") }
                .buttonStyle(.acornIcon(size: Self.noteButton))
                .keyboardShortcut(keys.combo(for: .denyWithNote)?.keyboardShortcut)
                .help(help("Deny and say why", .denyWithNote))
                .accessibilityLabel("Deny and say why")
        }
    }

    private func help(_ text: String, _ action: AppAction) -> String {
        keys.combo(for: action).map { "\(text) (\($0.display))" } ?? text
    }

    private func denyPanel(_ req: ApprovalRequest) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            ApprovalField("Why not, or what to do instead", text: $note, lines: 1...5)
                .focused($noteFocused)
                .onSubmit { deny(req) }
                .onAppear { noteFocused = true }
            HStack(spacing: 8) {
                Button("Deny") { deny(req) }
                    .buttonStyle(.acornPrimary(small: true, danger: true))
                Button("Back") { close() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                Text("\(botName(req)) reads this and goes on.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            }
        }
    }

    private func deny(_ req: ApprovalRequest) {
        let text = note.trimmingCharacters(in: .whitespacesAndNewlines)
        send(req, .init(.deny, answer: text.isEmpty ? nil : text))
    }

    private func open(_ p: Panel) { Motion.toggle(opening: true) { panel = p } }
    private func close() { Motion.toggle(opening: false) { panel = .none } }

    // MARK: Sending

    private func send(_ req: ApprovalRequest, _ body: ApprovalDecisionRequest) {
        let denied = body.decision == ApprovalDecision.deny.rawValue
        run(denied ? .denied : req.isQuestion ? .answered : .allowed) { try await store.decide(req, with: body) }
    }

    private func saveSecret(_ req: ApprovalRequest, _ value: String, _ allBots: Bool) {
        run(.allowed) { try await store.saveSecret(for: req, value: value, allBots: allBots) }
    }

    private func run(_ state: ApprovalState, _ work: @escaping () async throws -> Void) {
        guard !busy else { return }
        busy = true
        error = nil
        Task {
            do {
                try await work()
                withAnimation(Motion.gentle(Motion.standard)) { decidedLocally = state }
                onDecided()
                if state == .denied { Haptics.warning() } else { Haptics.success() }
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            busy = false
        }
    }
}

/// What is left of a card in the thread: one line. An ended card can be
/// given back to the bot from here.
struct ResolvedApprovalRow: View {
    var request: ApprovalRequest
    @Environment(AcornStore.self) private var store
    @State private var asking = false
    @State private var asked = false
    @State private var error: AcornError?

    var body: some View {
        let req = request
        let ok = req.state == .allowed || req.state == .answered
        let title = ToolTitle.approvalTitle(req.title, server: req.server, tool: req.tool)
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                // Done and allowed: a quiet line in the bot's turn, like
                // "Thought for 6s". Denied, expired, cancelled: kept visible.
                HStack(spacing: 6) {
                    if ok {
                        Image(systemName: "checkmark").font(.system(size: 9, weight: .bold)).foregroundStyle(AcornColor.moss)
                    } else {
                        Image(systemName: req.state == .denied ? "xmark.shield.fill" : "clock.badge.xmark").foregroundStyle(req.state == .denied ? AcornColor.rust : AcornColor.inkTertiary)
                    }
                    Text(title).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                    Text(ok ? ApprovalWords.state(req).lowercasedFirst : "· " + ApprovalWords.state(req))
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).layoutPriority(0.5)
                }
                .padding(.horizontal, ok ? 0 : 10).padding(.vertical, ok ? 0 : 6)
                .background((ok ? .clear : req.state == .denied ? AcornColor.rust : AcornColor.inkTertiary).opacity(0.09), in: Capsule())
                .accessibilityElement(children: .combine)
                .help(req.answer.map { "“\($0)”" } ?? title)
                if req.canAskAgain && !asked {
                    Button { ask() } label: {
                        HStack(spacing: 5) {
                            if asking { ProgressView().controlSize(.mini) }
                            Text("Ask Again")
                        }
                    }
                    .buttonStyle(.acornSecondary(small: true))
                    .disabled(asking)
                    .help("Gives the request back to the bot, which asks you again if it still needs it")
                    .layoutPriority(1)
                }
            }
            if let error { ErrorMessageView(error) }
        }
    }

    private func ask() {
        asking = true
        error = nil
        Task {
            do { try await store.askAgain(request); asked = true } catch { self.error = AcornError.from(error) }
            asking = false
        }
    }
}
