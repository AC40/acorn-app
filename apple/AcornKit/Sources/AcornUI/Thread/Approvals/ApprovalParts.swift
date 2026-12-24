import SwiftUI

// The small parts of an approval card.

enum ApprovalWords {
    /// How a card ended, and where.
    static func state(_ req: ApprovalRequest) -> String {
        // "Always allow" from a person stores both the person and the new rule.
        let person = req.decidedBy.flatMap { $0.isEmpty || $0 == "rule" ? nil : $0 }
        // `decidedBy` names the device or channel ("iPhone", "Telegram").
        let who = person.map { $0 == ApprovalRequest.safetyCheck ? " by the safety check" : " on \($0)" } ?? (req.ruleId != nil ? " by a rule" : "")
        switch req.state {
        case .allowed where req.overruledBy?.isEmpty == false: return "Allowed anyway on \(req.overruledBy!)"
        case .denied where req.isBlockedByCheck: return "Stopped by the safety check"
        case .allowed where req.isSecretRequest: return "Saved\(who)"
        case .allowed where req.isQuestion: return "Answered\(who)"
        case .allowed where !req.edits.isEmpty: return "Allowed with your changes\(who)"
        case .allowed: return (person != nil && req.ruleId != nil ? "Always allowed" : "Allowed") + who
        case .denied:
            let verb = req.isPermission ? "Denied" : req.isQuestion ? "Dismissed" : "Not now"
            if let note = req.answer, !note.isEmpty { return "\(verb)\(who): “\(note)”" }
            return verb + who
        case .answered: return "Answered"
        case .expired: return req.askedAgainAt == nil ? "Expired" : "Expired, asked again"
        case .cancelled: return req.askedAgainAt == nil ? "Canceled" : "Canceled, asked again"
        case .pending: return "Waiting"
        }
    }

    /// "Gmail › Send message".
    static func toolName(_ req: ApprovalRequest) -> String {
        guard let tool = req.tool, !tool.isEmpty else { return "Input" }
        guard let server = req.server, !server.isEmpty else { return ToolTitle.humanize(tool) }
        return "\(ToolTitle.humanize(server, titleCase: true)) › \(ToolTitle.humanize(tool))"
    }
}

/// "Ada wants to delete the bot @poet".
struct ApprovalSentence: View {
    var request: ApprovalRequest
    var bot: String

    var body: some View {
        text.font(.acornBody).foregroundStyle(AcornColor.ink)
            .fixedSize(horizontal: false, vertical: true)
            .textSelection(.enabled)
            .accessibilityAddTraits(.isHeader)
    }

    private var text: Text {
        let name = Text(bot).fontWeight(.semibold)
        if request.isQuestion {
            // Several questions stand on the card with their fields.
            guard request.questions.count > 1 else { return Text("\(name) asks: \(Text(request.allQuestions[0].text).fontWeight(.semibold))") }
            return Text("\(name) has \(request.questions.count) questions")
        }
        if let ask = request.secretRequest {
            return ask.replaces ? Text("\(name) needs a new value for \(Text(ask.name).font(.acornMono))") : Text("\(name) needs the secret \(Text(ask.name).font(.acornMono))")
        }
        return Text("\(name) wants to \(request.wish)")
    }
}

/// Why, in the bot's words. Shown as a quote: nobody checked it.
struct ApprovalReason: View {
    var request: ApprovalRequest
    var body: some View {
        if let reason = request.reason, !reason.isEmpty {
            Text("“\(reason)”").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityLabel("The bot says: \(reason)")
        }
    }
}

/// What the safety check thinks, and whose text the bot has read. On an open
/// card this is advice: the user decides.
struct ApprovalReviewNote: View {
    var request: ApprovalRequest

    /// The line "why Acorn asks" names the sources already when they are the reason.
    private var namesSources: Bool { !request.outside.isEmpty && request.because?.kind != .outside }

    var body: some View {
        if request.review != nil || namesSources {
            VStack(alignment: .leading, spacing: 4) {
                if let review = request.review {
                    line(Self.symbol(review), Self.tint(review), Text("\(Text(Self.verdict(review)).fontWeight(.semibold)) \(review.reason)"))
                }
                if namesSources {
                    line("person.2", AcornColor.inkTertiary, Text("Has read text from others: \(OutsideText.list(request.outside))"))
                        .help(request.outside.joined(separator: "\n"))
                }
            }
        }
    }

    private func line(_ symbol: String, _ tint: Color, _ text: Text) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Image(systemName: symbol).font(.system(size: 10.5, weight: .semibold)).foregroundStyle(tint).frame(width: textScaled(14)).accessibilityHidden(true)
            text.font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .combine)
    }

    static func verdict(_ r: ApprovalReview) -> String {
        if r.failed { return "The safety check could not judge this." }
        switch r.decision {
        case .allow: return "The safety check would allow it."
        case .deny: return "The safety check would stop it."
        case .ask: return "The safety check is not sure."
        }
    }
    static func symbol(_ r: ApprovalReview) -> String {
        r.failed ? "shield.slash" : r.decision == .allow ? "checkmark.shield" : r.decision == .deny ? "xmark.shield" : "questionmark.diamond"
    }
    static func tint(_ r: ApprovalReview) -> Color {
        r.failed ? AcornColor.inkTertiary : r.decision == .allow ? AcornColor.moss : r.decision == .deny ? AcornColor.rust : AcornColor.amber
    }
}

struct ApprovalWarnings: View {
    var request: ApprovalRequest

    var body: some View {
        if !request.warnings.isEmpty {
            FlowLayout(spacing: 6) {
                ForEach(request.warnings, id: \.self) { ApprovalWarningPill(warning: $0) }
            }
            .accessibilityElement(children: .contain)
        } else if !request.hasDetails || request.risk == .high {
            RiskBadge(request.risk)
        }
    }
}

struct ApprovalWarningPill: View {
    var warning: ApprovalWarning

    var body: some View {
        HStack(spacing: 4) {
            Image(systemName: Self.symbol(warning.kind)).font(.system(size: 9.5, weight: .semibold)).accessibilityHidden(true)
            Text(warning.text).font(.acornMicro).fixedSize(horizontal: false, vertical: true)
        }
        .foregroundStyle(Self.color(warning.kind))
        .padding(.horizontal, 7).padding(.vertical, 2.5)
        .acornSurface(Self.color(warning.kind).opacity(0.12), radius: Radius.m, stroke: .clear)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Warning: \(warning.text)")
    }

    static func symbol(_ kind: ApprovalWarning.Kind) -> String {
        switch kind {
        case .irreversible: return "arrow.uturn.backward.circle"
        case .sends: return "paperplane"
        case .costs: return "creditcard"
        case .leaves: return "arrow.up.forward"
        case .secret: return "key"
        case .admin: return "exclamationmark.shield"
        case .other: return "exclamationmark.circle"
        }
    }

    static func color(_ kind: ApprovalWarning.Kind) -> Color {
        switch kind {
        case .irreversible, .costs, .admin: return AcornColor.rust
        case .sends, .secret: return AcornColor.amber
        case .leaves, .other: return AcornColor.inkSecondary
        }
    }
}

/// How long the card stays open. Looks at the clock every 15 seconds, not
/// every frame: the text shows minutes.
struct ApprovalExpiryLabel: View {
    var request: ApprovalRequest

    var body: some View {
        if request.expiresAt != nil {
            TimelineView(.periodic(from: .now, by: 15)) { context in
                label(ApprovalExpiry.text(request.expiresAt, now: context.date) ?? "", close: ApprovalExpiry.isClose(request.expiresAt, now: context.date))
            }
        } else if request.hasDetails || request.isSecretRequest {
            label("Open until you answer", close: false)
        }
    }

    private func label(_ text: String, close: Bool) -> some View {
        HStack(spacing: 4) {
            Image(systemName: "clock").font(.system(size: 9.5)).accessibilityHidden(true)
            Text(text).monospacedDigit()
        }
        .foregroundStyle(close ? AcornColor.rust : AcornColor.inkTertiary)
        .help("Asked \(request.createdAt.formatted(date: .abbreviated, time: .shortened)). How long cards wait: Settings › Approvals.")
        .accessibilityElement(children: .combine)
    }
}

/// Why Acorn asks, as a way to the rule or setting behind it.
struct ApprovalBecauseLink: View {
    var request: ApprovalRequest
    @Environment(AcornStore.self) private var store
    /// Not there in the menu bar's tests and in previews.
    @Environment(AppModel.self) private var app: AppModel?
    @State private var rule: ApprovalRule?

    var body: some View {
        if let because = request.because {
            let text = Text(because.text)
            switch because.kind {
            case .rule:
                Button { openRule(because.ruleId) } label: { link(text) }
                    .buttonStyle(.plain)
                    .accessibilityHint("Opens the rule")
                    .sheet(item: $rule) { RuleSheet(rule: $0, botId: $0.botId) }
            case .preset where app != nil:
                Button { app?.botSettings = .init(botId: request.botId, section: .permissions) } label: { link(text) }
                    .buttonStyle(.plain)
                    .accessibilityHint("Opens how often this bot asks")
            default: text
            }
        }
    }

    private func link(_ text: Text) -> some View {
        Text("\(text) \(Image(systemName: "chevron.right"))").foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.leading)
    }

    private func openRule(_ id: String?) {
        Task {
            if !store.rules.contains(where: { $0.id == id }) { await store.loadRules() }
            rule = store.rules.first { $0.id == id }
            if rule == nil { store.report(AcornError(code: "not_found", message: "That rule is gone.", hint: "It was deleted after the bot asked.")) }
        }
    }
}

/// A text field on a card.
struct ApprovalField: View {
    var prompt: String
    @Binding var text: String
    var lines: ClosedRange<Int>

    init(_ prompt: String, text: Binding<String>, lines: ClosedRange<Int> = 1...1) {
        self.prompt = prompt
        _text = text
        self.lines = lines
    }

    var body: some View {
        TextField(prompt, text: $text, axis: lines.upperBound > 1 ? .vertical : .horizontal)
            .textFieldStyle(.plain)
            .lineLimit(lines)
            .font(.acornCallout)
            .padding(.horizontal, 10).padding(.vertical, 6)
            .acornSurface(AcornColor.sunken, radius: Radius.s)
            .accessibilityLabel(prompt)
    }
}

/// "Always allow": what the rule covers, before it is made.
struct AlwaysAllowPanel: View {
    var request: ApprovalRequest
    var bot: String
    var shortcut: KeyboardShortcut?
    var confirm: (RuleScope) -> Void
    var back: () -> Void
    @State private var scope: RuleScope?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("What may \(scope?.allBots == true ? "every bot" : bot) do without asking?").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
            RuleChoiceList(choices: request.ruleChoices, bot: bot, isCommand: request.isCommand, scope: $scope)
            HStack(spacing: 8) {
                Button("Allow and Remember") {
                    if let scope { confirm(scope) }
                }
                .buttonStyle(.acornPrimary(small: true))
                .keyboardShortcut(shortcut)
                Button("Back", action: back).buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
            }
            Text("You can change or delete the rule in Settings › Approvals.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        }
    }
}

/// The rules a request can become, narrow to wide, and for which bots.
struct RuleChoiceList: View {
    var choices: [RuleChoice]
    var bot: String
    var isCommand: Bool
    @Binding var scope: RuleScope?

    /// Narrow to wide, whatever the standard one is.
    private var sorted: [RuleChoice] {
        let order = ["exact", "prefix", "folder", "site", "tool", "kind"]
        return choices.enumerated().sorted {
            let a = order.firstIndex(of: $0.element.id) ?? order.count, b = order.firstIndex(of: $1.element.id) ?? order.count
            return (a, $0.offset) < (b, $1.offset)
        }.map(\.element)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(sorted.enumerated()), id: \.element.id) { i, c in
                    if i > 0 { RowDivider(inset: 34) }
                    row(c)
                }
            }
            .acornSurface(AcornColor.sunken.opacity(0.6), radius: Radius.m)
            if choices.first(where: { $0.id == scope?.choice })?.allBots == true {
                SegmentedChoice("For", selection: Binding(get: { scope?.allBots == true }, set: { scope?.allBots = $0 }), options: [false, true]) { $0 ? "All bots" : "Only \(bot)" }
                .fixedSize()
                .accessibilityLabel("Which bots the rule is for")
            }
        }
        .onAppear { if scope == nil, let first = choices.first { scope = RuleScope(choice: first.id) } }
    }

    private func row(_ c: RuleChoice) -> some View {
        let on = c.id == scope?.choice
        return Button { scope = RuleScope(choice: c.id, allBots: c.allBots && scope?.allBots == true) } label: {
            HStack(alignment: .top, spacing: 9) {
                Image(systemName: on ? "largecircle.fill.circle" : "circle").font(.system(size: 14))
                    .foregroundStyle(on ? AcornColor.accent : AcornColor.inkTertiary)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(c.title).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
                        if c.wide { Text("Wide").font(.acornMicro).foregroundStyle(AcornColor.amber).help("Covers much more than this one request") }
                    }
                    if let d = c.detail, !d.isEmpty {
                        Text(c.match.exact == true && c.match.pattern != nil ? ToolTitle.shortPath(d) : d)
                            .font(c.match.exact == true && isCommand ? .acornMono : .acornCaption)
                            .foregroundStyle(AcornColor.inkSecondary).lineLimit(2).truncationMode(.middle)
                    }
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 10).padding(.vertical, 8)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(on ? [.isButton, .isSelected] : .isButton)
    }
}
