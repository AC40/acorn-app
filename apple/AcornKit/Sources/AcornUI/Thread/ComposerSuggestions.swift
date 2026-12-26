import SwiftUI

/// Acorn's own slash commands. They run in the app; nothing is sent.
enum AcornCommand: String, CaseIterable, Identifiable {
    case model, effort, dictate, voice, side, compact, fresh, routine, stop, memory, files, settings, attach, new, help
    var id: String { rawValue }

    static func named(_ name: String) -> AcornCommand? {
        let aliases: [String: AcornCommand] = ["brain": .model, "think": .effort, "newbot": .new, "bot": .new, "cancel": .stop, "btw": .side, "clear": .fresh, "reset": .fresh, "commands": .help]
        return AcornCommand(rawValue: name.lowercased()) ?? aliases[name.lowercased()]
    }

    func summary(bot: Bot) -> String {
        switch self {
        case .model: return String(localized: "Switch the model or agent")
        case .effort: return String(localized: "Set how hard \(bot.name) thinks")
        case .voice: return String(localized: "Talk with \(bot.name)")
        case .dictate: return String(localized: "Speak instead of typing")
        case .side: return String(localized: "Ask without disturbing the chat")
        case .compact: return String(localized: "Make room in \(bot.name)'s session")
        case .fresh: return String(localized: "Start with an empty session")
        case .routine: return String(localized: "New routine for \(bot.name)")
        case .stop: return String(localized: "Stop the current turn")
        case .memory: return String(localized: "What \(bot.name) remembers")
        case .files: return String(localized: "\(bot.name)'s files and the shared folder")
        case .settings: return String(localized: "\(bot.name)'s settings")
        case .attach: return String(localized: "Attach files to the message")
        case .new: return String(localized: "Make a new bot")
        case .help: return String(localized: "Commands, skills and @ tags")
        }
    }

    /// What may follow the name.
    var argumentHint: String? {
        switch self {
        case .model: return String(localized: "model")
        case .effort: return String(localized: "level")
        case .routine: return String(localized: "what and when")
        case .side: return String(localized: "question")
        default: return nil
        }
    }

    var symbol: String {
        switch self {
        case .model: return "brain"
        case .effort: return "gauge.with.dots.needle.50percent"
        case .voice: return "waveform"
        case .dictate: return "mic.fill"
        case .routine: return "clock.arrow.circlepath"
        case .side: return AppAction.sideQuestion.symbol
        case .compact: return AppAction.compact.symbol
        case .fresh: return AppAction.freshSession.symbol
        case .stop: return "stop.fill"
        case .memory: return "books.vertical.fill"
        case .files: return "folder.fill"
        case .settings: return "slider.horizontal.3"
        case .attach: return "paperclip"
        case .new: return "plus"
        case .help: return "questionmark"
        }
    }

    var tint: Color {
        switch self {
        case .model, .effort, .fresh: return AcornColor.accent
        case .voice, .dictate, .compact: return AcornColor.plum
        case .routine, .side: return AcornColor.sky
        case .stop: return AcornColor.rust
        case .memory: return AcornColor.moss
        case .files: return AcornColor.accent
        case .settings, .attach, .help: return AcornColor.inkSecondary
        case .new: return AcornColor.moss
        }
    }
}

/// One row of the suggestion menu.
struct Suggestion: Identifiable {
    enum Icon {
        case symbol(String, Color)
        case bot(Bot)
        case brain(Brain)
        case connection(Connection)
        case level(Int, Int)
        case emoji(String)
    }

    enum Action {
        case acorn(AcornCommand)
        case agent(AgentCommand)
        case skill(String)
        case mention(Mention)
        case brain(Brain)
        case effort(String)
        case routine(String)
        case emoji(String)
    }

    var id: String
    var title: String
    var subtitle: String
    /// Small text at the end of the row: a hint, a handle.
    var trailing: String?
    /// The model or level the bot has now.
    var isCurrent = false
    var icon: Icon
    var action: Action
    var score: Int = 0
}

struct SuggestionGroup: Identifiable {
    var id: String { title }
    var title: String
    var items: [Suggestion]
}

/// A file found for `@`, with the root it is in.
struct IndexedFile: Hashable {
    var root: FileRoot
    var entry: FileEntry
}

/// Builds the menu for what is typed at the cursor.
struct SuggestionBuilder {
    var store: AcornStore
    var bot: Bot
    var voiceAvailable: Bool
    var files: [IndexedFile]
    /// In a group `@` lists its members.
    var kind: ThreadKind

    func isAvailable(_ c: AcornCommand) -> Bool {
        if let commands = kind.commands, !commands.contains(c) { return false }
        if c.needsEverything, !store.maySetUp { return false }
        switch c {
        case .stop: return bot.status.state.isBusy
        case .voice: return voiceAvailable && store.has(.voice)
        case .dictate: return store.has(.voice)
        case .routine: return store.has(.routines)
        case .effort: return BrainLevel(brain: bot.brain, models: store.models(for: bot.brain)) != nil
        default: return true
        }
    }

    func groups(for trigger: ComposerTrigger) -> [SuggestionGroup] {
        let q = trigger.query
        switch trigger.kind {
        case .command:
            let acorn = AcornCommand.allCases.filter(isAvailable).compactMap { c -> Suggestion? in
                guard let s = FuzzyMatch.score(q, c.rawValue) else { return nil }
                return Suggestion(id: "acorn:" + c.rawValue, title: "/" + c.rawValue, subtitle: c.summary(bot: bot), trailing: c.argumentHint,
                                  icon: .symbol(c.symbol, c.tint), action: .acorn(c), score: s)
            }
            // An agent command with the name of one of Acorn's would never be reached.
            let agent = (kind.group != nil ? [] : store.agentCommands[bot.id] ?? []).filter { AcornCommand.named($0.name) == nil }.compactMap { c -> Suggestion? in
                guard let s = FuzzyMatch.score(q, c.name) else { return nil }
                return Suggestion(id: "agent:" + c.name, title: "/" + c.name, subtitle: c.description, trailing: c.hint,
                                  icon: .brain(bot.brain), action: .agent(c), score: s)
            }
            return [SuggestionGroup(title: "Acorn", items: sorted(acorn, keepOrder: q.isEmpty)),
                    SuggestionGroup(title: store.sourceName(for: bot.brain), items: sorted(agent, keepOrder: q.isEmpty)),
                    SuggestionGroup(title: String(localized: "Skills"), items: skills(q))].filter { !$0.items.isEmpty }
        case .skill:
            let list = skills(q)
            return list.isEmpty ? [] : [SuggestionGroup(title: String(localized: "Skills"), items: list)]
        case .mention:
            return mentionGroups(q)
        case .emoji:
            let list = EmojiNames.search(q)
            return list.isEmpty ? [] : [SuggestionGroup(title: String(localized: "Emoji"), items: list.map { e in
                Suggestion(id: "emoji:" + e.emoji, title: ":\(e.name):", subtitle: "", icon: .emoji(e.emoji), action: .emoji(e.emoji))
            })]
        case .argument(let name):
            switch AcornCommand.named(name) {
            case .model?: return modelGroups(q)
            case .effort?: return effortGroups(q)
            case .routine?:
                let draft = ScheduleDraft.guess(from: q)
                return [SuggestionGroup(title: String(localized: "Routine"), items: [
                    Suggestion(id: "routine", title: q.isEmpty ? String(localized: "New routine") : String(localized: "New routine: \(q)"),
                               subtitle: draft.map { String(localized: "\($0.humanText) · check it in the next step") } ?? String(localized: "Say what and when, like “check my inbox every morning”"),
                               icon: .symbol(AcornCommand.routine.symbol, AcornCommand.routine.tint), action: .routine(q)),
                ])]
            default: return []
            }
        }
    }

    /// Best first, unless nothing is typed (then the list's own order).
    private func sorted(_ list: [Suggestion], keepOrder: Bool) -> [Suggestion] {
        keepOrder ? list : list.enumerated().sorted { ($0.element.score, -$0.offset) > ($1.element.score, -$1.offset) }.map(\.element)
    }

    private func skills(_ q: String) -> [Suggestion] {
        guard store.has(.skills) else { return [] }
        return sorted(store.skills.compactMap { s in
            guard let score = FuzzyMatch.score(q, s.name) else { return nil }
            return Suggestion(id: "skill:" + s.name, title: "$" + s.name, subtitle: s.description,
                              icon: .symbol("sparkles", AcornColor.moss), action: .skill(s.name), score: score)
        }, keepOrder: q.isEmpty)
    }

    private func mentionGroups(_ q: String) -> [SuggestionGroup] {
        let limit = q.isEmpty ? 5 : 8
        if let group = kind.group { return memberGroups(q, group) }
        let bots = store.bots.filter { $0.id != bot.id }.compactMap { b -> Suggestion? in
            guard let s = FuzzyMatch.score(q, any: [b.name, b.handle]) else { return nil }
            return Suggestion(id: "bot:" + b.id, title: b.name, subtitle: b.role.isEmpty ? "@" + b.handle : b.role, trailing: "@" + b.handle,
                              icon: .bot(b), action: .mention(Mention(kind: .bot, id: b.id, label: b.name)), score: s)
        }
        let fileRows = files.compactMap { f -> Suggestion? in
            let rel = String(f.entry.path.drop { $0 == "/" })
            guard let s = FuzzyMatch.score(q, any: [f.entry.name, rel]) else { return nil }
            let place: String
            switch f.root {
            case .shared: place = String(localized: "Shared")
            case .bot(let id): place = id == bot.id ? String(localized: "\(bot.name)'s files") : String(localized: "\(store.bot(id)?.name ?? String(localized: "Bot"))'s files")
            }
            let folder = (rel as NSString).deletingLastPathComponent
            return Suggestion(id: "file:" + Mention.fileId(root: f.root, path: f.entry.path), title: f.entry.name + (f.entry.isDir ? "/" : ""),
                              subtitle: folder.isEmpty ? place : "\(place) · \(folder)",
                              icon: .symbol(FileIcon.symbol(name: f.entry.name, mime: f.entry.mimeType ?? "", isDir: f.entry.isDir), f.entry.isDir ? AcornColor.accent : AcornColor.inkSecondary),
                              action: .mention(Mention(kind: .file, id: Mention.fileId(root: f.root, path: f.entry.path), label: f.entry.name)),
                              // Files near the top of a folder come first when nothing is typed.
                              score: s * 10 - rel.filter { $0 == "/" }.count)
        }
        let routines = (store.has(.routines) ? store.routines : []).compactMap { r -> Suggestion? in
            guard let s = FuzzyMatch.score(q, r.name) else { return nil }
            let owner = r.botId == bot.id ? nil : store.bot(r.botId)?.name
            return Suggestion(id: "routine:" + r.id, title: r.name, subtitle: [owner, r.scheduleText].compactMap { $0 }.joined(separator: " · "),
                              icon: .symbol("clock.arrow.circlepath", AcornColor.sky),
                              action: .mention(Mention(kind: .routine, id: r.id, label: r.name)), score: s + (r.botId == bot.id ? 1 : 0))
        }
        let connections = store.connections.compactMap { c -> Suggestion? in
            guard let s = FuzzyMatch.score(q, c.name) else { return nil }
            return Suggestion(id: "connection:" + c.id, title: c.name, subtitle: c.tools.isEmpty ? c.status.label : String(localized: "\(c.tools.count) tools"),
                              icon: .connection(c), action: .mention(Mention(kind: .connection, id: c.id, label: c.name)), score: s)
        }
        let skills = (store.has(.skills) ? store.skills : []).compactMap { s -> Suggestion? in
            guard let score = FuzzyMatch.score(q, s.name) else { return nil }
            return Suggestion(id: "skill:" + s.name, title: s.name, subtitle: s.description, icon: .symbol("sparkles", AcornColor.moss),
                              action: .mention(Mention(kind: .skill, id: s.name, label: s.name)), score: score)
        }
        func top(_ list: [Suggestion]) -> [Suggestion] {
            Array(sorted(list, keepOrder: false).prefix(limit))
        }
        return [SuggestionGroup(title: String(localized: "Bots"), items: top(bots)), SuggestionGroup(title: String(localized: "Files"), items: top(fileRows)),
                SuggestionGroup(title: String(localized: "Routines"), items: top(routines)), SuggestionGroup(title: String(localized: "Connections"), items: top(connections)),
                SuggestionGroup(title: String(localized: "Skills"), items: top(skills))].filter { !$0.items.isEmpty }
    }

    /// `@` in a group: everyone, then the members in order (the lead first).
    /// A named member answers; the others stay quiet unless asked.
    private func memberGroups(_ q: String, _ group: BotGroup) -> [SuggestionGroup] {
        var rows: [Suggestion] = []
        if let s = FuzzyMatch.score(q, any: ["everyone", "all"]) {
            rows.append(Suggestion(id: "bot:everyone", title: String(localized: "Everyone"), subtitle: String(localized: "All \(group.memberIds.count) members answer"), trailing: "@everyone",
                                   icon: .symbol("person.3.fill", AcornColor.accent),
                                   action: .mention(Mention(kind: .bot, id: "everyone", label: "everyone")), score: s))
        }
        for (i, b) in store.members(of: group).enumerated() {
            guard let s = FuzzyMatch.score(q, any: [b.name, b.handle]) else { continue }
            let role = b.role.isEmpty ? "@" + b.handle : b.role
            rows.append(Suggestion(id: "bot:" + b.id, title: b.name, subtitle: i == 0 ? String(localized: "Leads") + " · " + role : role, trailing: "@" + b.handle,
                                   icon: .bot(b), action: .mention(Mention(kind: .bot, id: b.id, label: b.name)), score: s))
        }
        let list = sorted(rows, keepOrder: q.isEmpty)
        return list.isEmpty ? [] : [SuggestionGroup(title: String(localized: "Members"), items: list)]
    }

    /// The favorites, then the models of every ready brain, the bot's own source first.
    private func modelGroups(_ q: String) -> [SuggestionGroup] {
        let current = bot.brain
        var sources: [(name: String, base: Brain, models: [ModelInfo])] =
            store.brains.agents.map { ($0.name, Brain.acp($0.id), $0.models) } + store.brains.providers.map { ($0.name, Brain.api($0.id), $0.models) }
        if let i = sources.firstIndex(where: { $0.base.kind == current.kind && $0.base.sourceId == current.sourceId }) {
            sources.insert(sources.remove(at: i), at: 0)
        }
        var favorites: [Suggestion] = []
        let groups = sources.compactMap { source -> SuggestionGroup? in
            let rows = source.models.compactMap { m -> Suggestion? in
                guard let s = FuzzyMatch.score(q, any: [m.name, m.id, source.name + " " + m.name]) else { return nil }
                var brain = source.base
                brain.model = m.id
                // Keep the options the new model also has.
                brain.options = m.kept(current.options)
                let row = Suggestion(id: "model:\(brain.kind.rawValue):\(brain.sourceId ?? ""):\(m.id)", title: m.name,
                                     subtitle: m.description ?? source.name, isCurrent: current.sameSource(as: brain) && current.model == m.id,
                                     icon: .brain(brain), action: .brain(brain), score: s)
                guard !store.isFavorite(brain) else { favorites.append(row); return nil }
                return row
            }
            return rows.isEmpty ? nil : SuggestionGroup(title: source.name, items: sorted(rows, keepOrder: q.isEmpty))
        }
        return favorites.isEmpty ? groups : [SuggestionGroup(title: String(localized: "Favorites"), items: sorted(favorites, keepOrder: q.isEmpty))] + groups
    }

    private func effortGroups(_ q: String) -> [SuggestionGroup] {
        guard let level = BrainLevel(brain: bot.brain, models: store.models(for: bot.brain)) else { return [] }
        var rows: [Suggestion] = level.values.enumerated().compactMap { i, v in
            guard let s = FuzzyMatch.score(q, any: [v, ModelOption.label(v)]) else { return nil }
            return Suggestion(id: "effort:" + v, title: ModelOption.label(v), subtitle: "",
                              isCurrent: level.index == i, icon: .level(i, level.values.count), action: .effort(v), score: s)
        }
        if let auto = level.automatic, let s = FuzzyMatch.score(q, any: [auto, "auto"]) {
            rows.append(Suggestion(id: "effort:" + auto, title: ModelOption.label(auto), subtitle: String(localized: "Let the agent choose"),
                                   isCurrent: level.index == nil, icon: .symbol("wand.and.sparkles", AcornColor.inkSecondary),
                                   action: .effort(auto), score: s))
        }
        return rows.isEmpty ? [] : [SuggestionGroup(title: level.option.name, items: sorted(rows, keepOrder: q.isEmpty))]
    }

    /// The one model that `/model words` names best, or nil when two are as good.
    func bestModel(_ words: String) -> Brain? {
        let rows = modelGroups(words).flatMap(\.items).sorted { $0.score > $1.score }
        guard let first = rows.first, rows.dropFirst().first?.score != first.score, case .brain(let brain) = first.action else { return nil }
        return brain
    }

    /// What the menu says when nothing matches.
    func emptyText(for trigger: ComposerTrigger) -> (title: String, hint: String?) {
        let q = trigger.query
        switch trigger.kind {
        case .command:
            return (String(localized: "No command named “/\(q)”"), bot.brain.kind == .acp ? String(localized: "Return sends it to the agent as typed.") : String(localized: "Return sends it as a message."))
        case .skill:
            if !store.has(.skills) { return (String(localized: "Skills are off"), String(localized: "Turn them on in Settings › Overview.")) }
            if store.skills.isEmpty { return (String(localized: "No skills yet"), String(localized: "Add one in Skills, in the Library.")) }
            return (String(localized: "No skill named “$\(q)”"), nil)
        case .mention:
            return (q.isEmpty ? String(localized: "Nothing to tag yet") : String(localized: "Nothing named “@\(q)”"), String(localized: "Bots, files, routines, connections and skills"))
        case .emoji:
            return (String(localized: "No emoji named “:\(q)”"), nil)
        case .argument(let name):
            switch AcornCommand.named(name) {
            case .model?: return (String(localized: "No model named “\(q)”"), String(localized: "Return opens the model picker."))
            case .effort?: return (String(localized: "No level named “\(q)”"), nil)
            default: return ("", nil)
            }
        }
    }

    /// Whether the menu has anything to say for this trigger (some arguments are free text).
    func shows(_ trigger: ComposerTrigger) -> Bool {
        // Most words after a colon are no emoji name: say nothing then.
        if trigger.kind == .emoji { return !EmojiNames.search(trigger.query, limit: 1).isEmpty }
        guard case .argument(let name) = trigger.kind else { return true }
        switch AcornCommand.named(name) {
        case .model?, .effort?, .routine?: return true
        default: return false
        }
    }
}

// MARK: - Menu

/// The suggestion menu above the message field: grouped rows, a highlight
/// the arrow keys move, a click or tap chooses.
struct SuggestionMenu: View {
    #if os(macOS)
    static let showsHighlight = true
    #else
    static let showsHighlight = false
    #endif
    /// The menu's corner, and how far its rows stay from its edge.
    static let radius = Radius.panel
    static let inset: CGFloat = 4
    var groups: [SuggestionGroup]
    var highlighted: String?
    var empty: (title: String, hint: String?)
    var maxHeight: CGFloat
    var onChoose: (Suggestion) -> Void
    var onHover: (String) -> Void

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 1) {
                    if groups.isEmpty {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(empty.title).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                            if let hint = empty.hint { Text(hint).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
                        }
                        .padding(.horizontal, 12).padding(.vertical, 10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .accessibilityIdentifier("composer.suggestions.empty")
                    }
                    ForEach(groups) { group in
                        Text(group.title.uppercased())
                            .font(.system(size: 10, weight: .semibold)).tracking(0.4)
                            .foregroundStyle(AcornColor.inkTertiary)
                            .padding(.horizontal, 12).padding(.top, group.id == groups.first?.id ? 6 : 10).padding(.bottom, 3)
                        ForEach(group.items) { item in
                            // Touch has no highlight to move: a row is chosen by tapping it.
                            SuggestionRow(item: item, highlighted: Self.showsHighlight && item.id == highlighted)
                                .id(item.id)
                                .onTapGesture { onChoose(item) }
                                #if os(macOS)
                                .onHover { if $0 { onHover(item.id) } }
                                #endif
                        }
                    }
                }
                .padding(Self.inset)
            }
            .scrollBounceBehavior(.basedOnSize)
            .onChange(of: highlighted) { _, id in 
                guard let id else { return }
                proxy.scrollTo(id)
                #if os(macOS)
                // The keyboard stays in the message field, so say what is chosen.
                if let item = groups.lazy.flatMap(\.items).first(where: { $0.id == id }) { Speak.now(item.title) }
                #endif
            }
        }
        .frame(maxHeight: maxHeight)
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityIdentifier("composer.suggestions")
    }
}

struct SuggestionRow: View {
    var item: Suggestion
    var highlighted: Bool

    var body: some View {
        HStack(spacing: 10) {
            icon.frame(width: textScaled(24), height: textScaled(24))
            VStack(alignment: .leading, spacing: 1) {
                Text(item.title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                if !item.subtitle.isEmpty {
                    Text(item.subtitle).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                }
            }
            Spacer(minLength: 6)
            if let t = item.isCurrent ? String(localized: "current") : item.trailing {
                // A long hint of an agent's command gives way first; it must not
                // make the menu wider than the message field.
                let short = t.count <= 16
                Text(t).font(.acornMicro).foregroundStyle(item.isCurrent ? AcornColor.accent : AcornColor.inkTertiary).lineLimit(1)
                    .fixedSize(horizontal: short, vertical: false).layoutPriority(short ? 0 : -1)
            }
            #if os(macOS)
            if highlighted { Image(systemName: "return").font(.system(size: 10, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary) }
            #endif
        }
        .padding(.horizontal, 8).padding(.vertical, 5)
        // Concentric with the menu's corner: the first and last rows sit in it.
        .background(highlighted ? AcornColor.accentSoft : .clear,
                    in: RoundedRectangle(cornerRadius: Radius.inside(SuggestionMenu.radius, inset: SuggestionMenu.inset), style: .continuous))
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        .accessibilityAddTraits(highlighted ? .isSelected : [])
    }

    @ViewBuilder private var icon: some View {
        switch item.icon {
        case .symbol(let name, let tint):
            SymbolTile(name, tint: tint, size: 24)
        case .bot(let bot):
            BlobView(avatar: bot.avatar, animated: false)
        case .brain(let brain):
            BrainSourceIcon(brain: brain, size: 18).frame(width: textScaled(24), height: textScaled(24))
        case .connection(let c):
            ConnectionIcon(c, size: 22)
        case .level(let i, let n):
            LevelBars(level: i, count: n).frame(width: textScaled(24), height: textScaled(24))
        case .emoji(let e):
            Text(e).font(.system(size: 18)).accessibilityHidden(true)
        }
    }
}

// MARK: - Help

/// `/help`: what the three keys do and every command.
struct ComposerHelpSheet: View {
    var bot: Bot
    var builder: SuggestionBuilder
    @Environment(AcornStore.self) private var store

    var body: some View {
        SheetScaffold(String(localized: "Commands"), size: CGSize(width: 480, height: 560), cancelTitle: String(localized: "Done")) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    VStack(alignment: .leading, spacing: 8) {
                        keyLine("/", String(localized: "Commands: Acorn's own, then \(store.sourceName(for: bot.brain))'s and your skills. Only at the start of a message."))
                        keyLine("$", String(localized: "Use a skill: “$trip-planner Rome in May”."))
                        keyLine("@", String(localized: "Tag a bot, a file, a routine, a connection or a skill. \(bot.name) gets what it needs to find it."))
                        keyLine(":", String(localized: "An emoji by its name: “:smi” lists smileys, “:tada:” is 🎉."))
                    }
                    ForEach(builder.groups(for: ComposerTrigger(kind: .command, query: "", range: "".startIndex..<"".endIndex))) { group in
                        VStack(alignment: .leading, spacing: 0) {
                            Text(group.title).acornSectionLabel().padding(.bottom, 4)
                            ForEach(group.items) { item in
                                SuggestionRow(item: item, highlighted: false)
                            }
                        }
                    }
                }
                .padding(20)
            }
        }
    }

    private func keyLine(_ key: String, _ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Text(key).font(.system(size: 15, weight: .bold, design: .monospaced)).foregroundStyle(AcornColor.accent).frame(width: textScaled(18))
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
        }
    }
}
