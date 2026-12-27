import SwiftUI

/// Allow / deny / ask rules, global or for one bot.
public struct RulesEditor: View {
    var botId: String?
    @Environment(AcornStore.self) private var store
    @State private var editing: RuleEditRequest?
    /// The groups that show all their rules.
    @State private var unfolded: Set<String> = []
    private static let first = 5

    public init(botId: String?) { self.botId = botId }

    struct RuleEditRequest: Identifiable {
        var rule: ApprovalRule?
        var id: String { rule?.id ?? "new" }
    }

    public var body: some View {
        let shared = store.rules.filter { $0.botId == nil }
        VStack(alignment: .leading, spacing: 22) {
            if let botId {
                group(String(localized: "Rules for \(store.bot(botId)?.name ?? String(localized: "this bot"))"), store.rules.filter { $0.botId == botId }.endedLast(), footer: String(localized: "Overrides the approval level above. “Always Allow” adds rules here."), adds: true)
                if !shared.isEmpty { group(String(localized: "Global rules"), shared.endedLast(), footer: String(localized: "Also apply here. Edits affect all bots."), adds: false) }
            } else {
                group(String(localized: "Rules"), store.rules.endedLast(), footer: String(localized: "Overrides per-bot approval levels. “Always Allow” adds rules here."), adds: true)
            }
        }
        .task { await store.loadRules() }
        .sheet(item: $editing) { req in RuleSheet(rule: req.rule, botId: req.rule.map(\.botId) ?? botId) }
    }

    private func group(_ title: String, _ rules: [ApprovalRule], footer: String, adds: Bool) -> some View {
        let isLong = rules.count > Self.first + 1
        let shown = isLong && !unfolded.contains(title) ? Array(rules.prefix(Self.first)) : rules
        return SettingsGroup(title, footer: footer) {
            if rules.isEmpty {
                Text("No rules yet.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).groupRow(vertical: 12)
            }
            ForEach(Array(shown.enumerated()), id: \.element.id) { idx, rule in
                if idx > 0 { RowDivider() }
                Button { editing = RuleEditRequest(rule: rule) } label: { RuleRow(rule: rule, showsScope: botId == nil) }
                    .buttonStyle(.acornRow)
            }
            if isLong {
                RowDivider()
                FoldRow(title: shown.count == rules.count ? String(localized: "Show Fewer") : String(localized: "Show \(rules.count - shown.count) More"), inset: Space.m) {
                    let opening = !unfolded.contains(title)
                    Motion.toggle(opening: opening) { if opening { unfolded.insert(title) } else { unfolded.remove(title) } }
                }
            }
            if adds {
                RowDivider(inset: 0)
                AddRow(String(localized: "Add Rule")) { editing = RuleEditRequest(rule: nil) }
            }
        }
    }
}

struct RuleRow: View {
    var rule: ApprovalRule
    var showsScope: Bool
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 12) {
            // As wide as the longest of the words, so that the rows line up in
            // every language and no word gets smaller letters.
            ZStack {
                ForEach(RuleAction.allCases, id: \.self) { Text($0.title).hidden() }
                Text(rule.action.title)
            }
            .font(.acornMicro)
            .foregroundStyle(color)
            .lineLimit(1).fixedSize().padding(.horizontal, 6)
            .frame(minWidth: textScaled(44))
            .padding(.vertical, 3)
            .background(color.opacity(0.12), in: Capsule())
            VStack(alignment: .leading, spacing: 2) {
                Text(name).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(2)
                if !details.isEmpty {
                    Text(details.joined(separator: " · "))
                        .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                }
            }
            Spacer()
        }
        .groupRow(vertical: 9)
        .contentShape(Rectangle())
        .opacity(rule.hasEnded() ? 0.55 : 1)
    }

    var color: Color { rule.action == .allow ? AcornColor.moss : rule.action == .deny ? AcornColor.rust : AcornColor.amber }

    /// The server names a rule "Always allow: git status". The colored word
    /// before it says the first half already.
    var name: String {
        if rule.description.isEmpty { return humanMatch }
        for start in ["Always allow: ", "Always deny: ", "Always ask: ", "Allow: ", "Deny: ", "Ask: "] where rule.description.hasPrefix(start) { return String(rule.description.dropFirst(start.count)) }
        return rule.description
    }

    var details: [String] {
        var d: [String] = []
        if let end = rule.endText() { d.append(end) }
        if !rule.description.isEmpty { d.append(matchText) }
        if showsScope { d.append(rule.botId.flatMap { store.bot($0)?.name } ?? String(localized: "All bots")) }
        if rule.hits > 0 { d.append(rule.hits == 1 ? String(localized: "used once") : String(localized: "used \(rule.hits)×")) }
        return d
    }

    /// A sentence for rules without a description.
    var humanMatch: String {
        let m = rule.match
        if let server = m.server { return "\(server) › \(m.tool ?? String(localized: "any tool"))" }
        if let kind = m.kind {
            if let pat = m.pattern { return String(localized: "\(ToolKind.title(of: kind)) matching “\(ToolTitle.shortPath(pat))”") }
            return String(localized: "Every \(ToolKind.title(of: kind).afterOtherWords) action")
        }
        if let tool = m.tool { return String(localized: "Tool \(tool)") }
        return String(localized: "Everything")
    }

    var matchText: String {
        var p: [String] = []
        if let k = rule.match.kind { p.append(ToolKind.title(of: k).afterOtherWords) }
        // Acorn's own tools have the server as their kind: once is enough.
        if let s = rule.match.server, s != rule.match.kind { p.append(s) }
        if let t = rule.match.tool { p.append(t) }
        if let pat = rule.match.pattern { p.append(String(localized: "“\(ToolTitle.shortPath(pat))”")) }
        return p.isEmpty ? String(localized: "everything") : p.joined(separator: " › ")
    }
}

struct RuleSheet: View {
    var rule: ApprovalRule?
    var botId: String?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var scope: String?
    @State private var action: RuleAction = .allow
    @Environment(AppModel.self) private var app
    @Environment(\.undoHost) private var undoHost
    @State private var kind = ""
    @State private var server = ""
    @State private var tool = ""
    @State private var pattern = ""
    @State private var description = ""
    @State private var end: String?
    /// The fields hold the rule.
    @State private var ready = false
    @State private var endChoices: [RuleEndChoice] = []
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold(rule == nil ? String(localized: "New Rule") : String(localized: "Edit Rule"), size: CGSize(width: 500, height: rule == nil ? 500 : 560),
                      confirm: SheetConfirm(String(localized: "Save"), action: save)) {
            Form {
                Section {
                    SegmentedChoice(String(localized: "Action (rule)", defaultValue: "Action"), selection: $action, options: [.allow, .ask, .deny], showsTitle: true) { $0 == .allow ? String(localized: "Allow") : $0 == .deny ? String(localized: "Deny") : String(localized: "Ask") }
                    PopUpPicker(String(localized: "Applies to"), selection: $scope) {
                        Text("All bots").tag(String?.none)
                        ForEach(store.bots) { Text($0.name).tag(String?.some($0.id)) }
                    }
                }
                Section {
                    PopUpPicker(String(localized: "Kind"), selection: $kind) {
                        Text("Any").tag("")
                        ForEach(["execute", "edit", "delete", "fetch", "mcp", "computer", "apple", "mail", "acorn"], id: \.self) { Text($0).tag($0) }
                    }
                    TextField("Connection", text: $server, prompt: Text("github (optional)"))
                    TextField("Tool", text: $tool, prompt: Text("create_* (glob, optional)")).font(.acornMono)
                    TextField("Pattern", text: $pattern, prompt: Text("git status* (glob over command, title or URL)")).font(.acornMono)
                } header: { Text("Match") } footer: {
                    if isExact { Text("Matches literally (* and ? aren’t wildcards). Editing the text re-enables wildcards.") }
                }
                RuleEndField(rule: rule, choices: endChoices, end: $end)
                Section { RulePreviewLine(input: ready ? ApprovalRuleInput(botId: scope, match: input.match, action: action, description: "") : nil) }
                Section { TextField("Description", text: $description, prompt: Text("Let bots read git status")) }
                if let error { Section { ErrorMessageView(error) } }
                if let rule {
                    Section {
                        Button("Delete Rule", role: .destructive) {
                            Task { do { try await app.delete(.rule(rule), host: undoHost); dismiss() } catch { self.error = AcornError.from(error) } }
                        }
                        .tint(AcornColor.rust)
                    }
                }
            }
            .formStyle(.grouped)
            .autocorrectionDisabled()
            .task { endChoices = (try? await store.api.approvalSettings().endChoices) ?? [] }
            .onAppear {
                scope = rule?.botId ?? botId
                ready = true
                if let r = rule {
                    action = r.action; kind = r.match.kind ?? ""; server = r.match.server ?? ""; tool = r.match.tool ?? ""
                    pattern = r.match.pattern ?? ""; description = r.description
                }
            }
        }
    }

    /// A rule made on a card is for exactly its text, until the text changes.
    var isExact: Bool { rule?.match.exact == true && pattern == rule?.match.pattern }

    private var input: ApprovalRuleInput {
        func opt(_ s: String) -> String? { let t = s.trimmingCharacters(in: .whitespaces); return t.isEmpty ? nil : t }
        return ApprovalRuleInput(botId: scope, match: RuleMatch(kind: opt(kind), server: opt(server), tool: opt(tool), pattern: opt(pattern),
                                                                // The same text stays exact; a new one is a pattern.
                                                                exact: isExact ? true : nil),
                                 action: action, description: description, end: end)
    }

    func save() {
        let input = input
        Task {
            do { try await store.saveRule(id: rule?.id, input); dismiss() } catch { self.error = AcornError.from(error) }
        }
    }
}
