import SwiftUI

/// Brain label for chips: logo, "Opus 5.5", and the effort as bars. The logo
/// says whose model it is; the name of the agent shows only without a model.
struct BrainChipLabel: View {
    var brain: Brain
    /// As high as the round buttons beside it (nil = as high as its text).
    var height: CGFloat?
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 5) {
            BrainSourceIcon(brain: brain, size: 14)
            Text(store.shortModelName(for: brain) ?? store.sourceName(for: brain)).font(.acornCaption.weight(.semibold)).lineLimit(1)
            if let level = BrainLevel(brain: brain, models: store.models(for: brain)), let index = level.index {
                LevelBars(level: index, count: level.values.count)
                    .accessibilityLabel("\(level.option.name): \(BrainPicker.optionLabel(level.values[index]))")
            }
            PopUpChevron()
        }
        .brainPill(height: height)
    }
}

/// The same pill while nobody has chosen a brain.
struct AutomaticBrainLabel: View {
    var body: some View {
        HStack(spacing: 5) {
            Image(systemName: "cpu").font(.system(size: 11)).foregroundStyle(AcornColor.inkSecondary)
            Text("Automatic").font(.acornCaption.weight(.semibold))
            PopUpChevron()
        }
        .brainPill()
    }
}

private extension View {
    func brainPill(height: CGFloat? = nil) -> some View {
        foregroundStyle(AcornColor.ink)
            .padding(.horizontal, height == nil ? 8 : 10).padding(.vertical, height == nil ? 4.5 : 0)
            .frame(height: height)
            .acornPill(AcornColor.control)
            .contentShape(Capsule())
    }
}

/// The option of a model that is a scale (effort, reasoning): its steps in
/// order and where the brain stands on it.
struct BrainLevel {
    var option: ModelOption
    /// The steps from least to most, without "default".
    var values: [String]
    /// The value that leaves the choice to the agent ("default", "auto"), when the option has one.
    var automatic: String?
    /// The brain's step; nil when it is on automatic.
    var index: Int?

    private static let scale = ["none", "off", "minimal", "min", "low", "medium", "med", "high", "xhigh", "x-high", "extra-high", "max", "maximum", "ultra"]
    private static let automaticWords: Set<String> = ["default", "auto", "automatic"]
    private static let levelIds: Set<String> = ["effort", "reasoning", "reasoning_effort", "reasoningeffort", "thinking", "thinking_level"]

    init?(option: ModelOption, value: String?) {
        let automatic = option.values.first { Self.automaticWords.contains($0.lowercased()) }
        let steps = option.values.filter { $0 != automatic }
        let known = steps.allSatisfy { Self.scale.contains($0.lowercased()) }
        guard steps.count >= 3, known || Self.levelIds.contains(option.id.lowercased()) else { return nil }
        self.option = option
        self.automatic = automatic
        // Agents list the steps in their own order; a known scale is put in order.
        values = known ? steps.sorted { Self.scale.firstIndex(of: $0.lowercased())! < Self.scale.firstIndex(of: $1.lowercased())! } : steps
        let current = value ?? option.default ?? automatic
        index = current.flatMap { values.firstIndex(of: $0) }
    }

    /// The first scale option of the brain's model.
    init?(brain: Brain, models: [ModelInfo]) {
        guard let model = models.first(where: { $0.id == brain.model }) else { return nil }
        for option in model.options {
            if let level = BrainLevel(option: option, value: brain.options?[option.id]) { self = level; return }
        }
        return nil
    }

    /// The brain one step up or down the scale, or nil at the end of it.
    static func stepped(_ brain: Brain, models: [ModelInfo], by delta: Int) -> Brain? {
        guard let level = BrainLevel(brain: brain, models: models) else { return nil }
        let from = level.index ?? (delta > 0 ? -1 : level.values.count)
        let to = from + delta
        guard level.values.indices.contains(to) else { return nil }
        var next = brain
        var options = next.options ?? [:]
        options[level.option.id] = level.values[to]
        next.options = options
        return next
    }
}

/// A level as rising bars, like signal strength.
struct LevelBars: View {
    var level: Int
    var count: Int

    var body: some View {
        HStack(alignment: .bottom, spacing: 1.5) {
            ForEach(0..<count, id: \.self) { i in
                RoundedRectangle(cornerRadius: 0.8)
                    .fill(i <= level ? AcornColor.accent : AcornColor.inkTertiary.opacity(0.4))
                    .frame(width: 2.5, height: 4 + CGFloat(i) * 6 / CGFloat(max(count - 1, 1)))
            }
        }
        .frame(height: 10, alignment: .bottom)
    }
}

/// A slider with one stop for each step of a scale and the names under it.
struct LevelSlider: View {
    var values: [String]
    /// The chosen step; nil draws the scale without a thumb (automatic).
    var index: Int?
    var onChange: (String) -> Void
    @State private var dragIndex: Int?
    @FocusState private var focused: Bool

    /// About as wide as the name of a step is.
    private static func width(_ value: String) -> CGFloat { CGFloat(BrainPicker.optionLabel(value).count) * textScaled(5.6) }

    /// Room at both ends for the names of the first and last stop.
    private let inset: CGFloat = 24

    var body: some View {
        GeometryReader { geo in
            let step = values.count > 1 ? (geo.size.width - inset * 2) / CGFloat(values.count - 1) : 0
            let shown = dragIndex ?? index
            // Names that would run into each other: only the ends and the chosen step have one.
            let roomy = values.indices.dropFirst().allSatisfy { (Self.width(values[$0 - 1]) + Self.width(values[$0])) / 2 + 4 <= step }
            ZStack(alignment: .topLeading) {
                Color.clear.acornPill(AcornColor.sunken)
                    .frame(width: max(geo.size.width - inset * 2, 0) + 10, height: 6).offset(x: inset - 5, y: 6)
                if let shown {
                    Capsule().fill(AcornColor.accent).frame(width: CGFloat(shown) * step + 10, height: 6).offset(x: inset - 5, y: 6)
                }
                ForEach(values.indices, id: \.self) { i in
                    let reached = shown.map { i <= $0 } ?? false
                    Circle().fill(reached ? AcornColor.onAccent.opacity(0.85) : AcornColor.inkTertiary.opacity(0.55))
                        .frame(width: 3, height: 3).offset(x: inset + CGFloat(i) * step - 1.5, y: 7.5)
                    let last = values.count - 1
                    if roomy || i == shown || (i == 0 && shown != 1) || (i == last && shown != last - 1) {
                        // The names of both ends stay inside the slider.
                        let isWide = Self.width(values[i]) > inset * 2
                        let side: Alignment = isWide && i == last ? .trailing : isWide && i == 0 ? .leading : .center
                        Text(BrainPicker.optionLabel(values[i]))
                            .font(.acornMicro.weight(i == shown ? .semibold : .regular))
                            .foregroundStyle(i == shown ? AcornColor.accent : AcornColor.inkTertiary)
                            .fixedSize()
                            .frame(width: 60, alignment: side)
                            .offset(x: side == .trailing ? geo.size.width - 60 : side == .leading ? 0 : inset + CGFloat(i) * step - 30, y: 21)
                    }
                }
                if let shown {
                    Circle().fill(.white)
                        .overlay(Circle().strokeBorder(AcornColor.accent, lineWidth: 1.5))
                        .shadow(color: .black.opacity(0.18), radius: 1.5, y: 0.5)
                        .frame(width: 16, height: 16)
                        .offset(x: inset + CGFloat(shown) * step - 8, y: 1)
                }
            }
            .frame(width: geo.size.width, height: 36, alignment: .topLeading)
            .contentShape(Rectangle())
            .gesture(DragGesture(minimumDistance: 0)
                .onChanged { g in
                    let i = min(max(Int(((g.location.x - inset) / max(step, 1)).rounded()), 0), values.count - 1)
                    if i != dragIndex { dragIndex = i; Haptics.selection() }
                }
                .onEnded { _ in
                    if let i = dragIndex, i != index { onChange(values[i]) }
                    dragIndex = nil
                })
        }
        .frame(height: 36)
        .animation(Motion.quick, value: index)
        .focusable()
        .focused($focused)
        .focusEffectDisabled()
        .onKeyPress(.leftArrow) { move(-1) }
        .onKeyPress(.rightArrow) { move(1) }
        .accessibilityElement()
        .accessibilityValue(index.map { BrainPicker.optionLabel(values[$0]) } ?? "Default")
        .accessibilityAdjustableAction { direction in _ = move(direction == .increment ? 1 : -1) }
    }

    private func move(_ delta: Int) -> KeyPress.Result {
        let to = (index ?? (delta > 0 ? -1 : values.count)) + delta
        guard values.indices.contains(to) else { return .ignored }
        onChange(values[to])
        return .handled
    }
}

/// The mark of an agent or a model provider: its real logo when Acorn has
/// it, else a symbol on a tinted tile.
struct BrainSourceIcon: View {
    var brain: Brain
    var size: CGFloat
    @Environment(AcornStore.self) private var store: AcornStore?

    var body: some View {
        if let logo {
            LogoMark(logo: logo, size: size)
        } else {
            Image(systemName: brain.kind == .acp ? "cpu" : "key.fill")
                .font(.system(size: size * 0.56, weight: .semibold))
                .foregroundStyle(brain.kind == .acp ? AcornColor.onAccent : .white)
                .frame(width: textScaled(size), height: textScaled(size))
                .background((brain.kind == .acp ? AcornColor.accent : AcornColor.plum).gradient, in: RoundedRectangle(cornerRadius: size * 0.26, style: .continuous))
        }
    }

    private var logo: BrandLogo? {
        switch brain.kind {
        case .acp:
            return BrandLogos.agent(id: brain.agentId ?? "")
        case .api:
            let provider = store?.provider(brain.provider)
            return BrandLogos.provider(id: brain.provider ?? "", kind: provider?.kind, name: provider?.name, baseURL: provider?.baseUrl)
        case .unknown:
            return nil
        }
    }
}

/// The brain picker, after T3 Code's: a rail with the logo of every agent
/// and API provider, the models of the chosen one, and the options of the
/// chosen model. A scale such as effort is a slider, a switch is a switch.
/// Typing searches the models of all sources; the arrow keys and Return
/// choose without the mouse.
public struct BrainPicker: View {
    public var current: Brain
    public var onSelect: (Brain) -> Void
    public var onClose: (() -> Void)?
    /// In a settings page the picker fills the width and shows the whole list.
    public var embedded = false
    /// What happens when another agent or provider is chosen.
    var switchNote = "Switching agents hands the conversation over with a summary."
    /// The bot whose brain this is: a switch that loses part of its session
    /// is then asked about first. Nil where nothing runs yet.
    var botId: String?
    /// A brain chosen elsewhere (`/model x`) that waits for the answer.
    var proposed: Brain?

    @Environment(AcornStore.self) private var store
    @State private var query = ""
    @State private var draft: Brain
    /// The source whose models the list shows (`Source.key`).
    @State private var rail: String
    /// The row the arrow keys are on (`Row.id`).
    @State private var highlighted: String?
    /// The switch that waits for the user's answer, and what it loses.
    @State private var pending: (brain: Brain, preview: SwitchPreview)?
    @State private var previewError: AcornError?
    @FocusState private var searchFocused: Bool
    /// The favorites as they were when this list opened (`Row.id`). They stand
    /// first; a new star does not move the row away from under the pointer.
    @State private var leading: Set<String> = []
    @State private var hovered: String?
    @Namespace private var railSpace

    /// The rail's entry for the favorites of all sources.
    private static let favorites = "favorites"

    init(current: Brain, switchNote: String, onSelect: @escaping (Brain) -> Void) {
        self.init(current: current, onSelect: onSelect)
        self.switchNote = switchNote
    }

    init(current: Brain, botId: String, proposed: Brain? = nil, embedded: Bool = false, onSelect: @escaping (Brain) -> Void, onClose: (() -> Void)? = nil) {
        self.init(current: current, embedded: embedded, onSelect: onSelect, onClose: onClose)
        self.botId = botId
        self.proposed = proposed
    }

    public init(current: Brain, embedded: Bool = false, onSelect: @escaping (Brain) -> Void, onClose: (() -> Void)? = nil) {
        self.current = current
        self.embedded = embedded
        self.onSelect = onSelect
        self.onClose = onClose
        _draft = State(initialValue: current)
        _rail = State(initialValue: Source.key(current.kind, current.sourceId ?? ""))
    }

    struct Source: Identifiable {
        var id: String
        var kind: BrainKind
        var name: String
        var models: [ModelInfo]
        var note: String

        static func key(_ kind: BrainKind, _ id: String) -> String { "\(kind.rawValue):\(id)" }
        var key: String { Self.key(kind, id) }
        var brain: Brain { Brain(kind: kind, agentId: kind == .acp ? id : nil, provider: kind == .api ? id : nil) }
    }

    struct Row: Identifiable {
        var source: Source
        var model: ModelInfo?
        var id: String { source.key + "/" + (model?.id ?? "") }
        var brain: Brain {
            var b = source.brain
            b.model = model?.id
            return b
        }
    }

    var sources: [Source] {
        let agents = store.brains.agents.map { Source(id: $0.id, kind: .acp, name: $0.name, models: $0.models, note: "Agent") }
        let providers = store.brains.providers.map { Source(id: $0.id, kind: .api, name: $0.name, models: $0.models, note: "API key") }
        return agents + providers
    }

    private var searching: Bool { !query.trimmingCharacters(in: .whitespaces).isEmpty }

    private var showsFavorites: Bool { !searching && rail == Self.favorites }

    private func favoriteGroups(_ all: [Source]) -> [(source: Source, rows: [Row])] {
        all.compactMap { source in
            let rows = source.models.map { Row(source: source, model: $0) }.filter { store.isFavorite($0.brain) }
            return rows.isEmpty ? nil : (source, rows)
        }
    }

    /// The favorites before the others.
    private func arranged(_ rows: [Row]) -> [Row] {
        rows.filter { leading.contains($0.id) } + rows.filter { !leading.contains($0.id) }
    }

    private func readFavorites() { leading = Set(favoriteGroups(sources).flatMap(\.rows).map(\.id)) }

    /// The sources in the list with their rows: the chosen source, the ones with favorites, or every source with a match while searching.
    var groups: [(source: Source, rows: [Row])] {
        let all = sources
        if showsFavorites { return favoriteGroups(all) }
        guard searching else {
            guard let source = all.first(where: { $0.key == rail }) ?? all.first else { return [] }
            let rows = source.models.isEmpty ? [Row(source: source, model: nil)] : arranged(source.models.map { Row(source: source, model: $0) })
            return [(source, rows)]
        }
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        return all.compactMap { source in
            let models = source.name.lowercased().contains(q) ? source.models
                : source.models.filter { $0.name.lowercased().contains(q) || $0.id.lowercased().contains(q) }
            return models.isEmpty ? nil : (source, arranged(models.map { Row(source: source, model: $0) }))
        }
    }

    public var body: some View {
        let groups = groups
        let rows = groups.flatMap(\.rows)
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass").foregroundStyle(AcornColor.inkTertiary)
                TextField("Search models", text: $query)
                    .textFieldStyle(.plain)
                    .font(.acornBody)
                    .focused($searchFocused)
                    .accessibilityIdentifier("brain.search")
                    .onKeyPress(.downArrow) { move(1, in: rows) }
                    .onKeyPress(.upArrow) { move(-1, in: rows) }
                    .onSubmit { if let row = rows.first(where: { $0.id == highlighted }) ?? (searching ? rows.first : nil) { choose(row, closes: true) } }
                if searching {
                    Button { query = "" } label: { Image(systemName: "xmark.circle.fill").foregroundStyle(AcornColor.inkTertiary) }
                        .buttonStyle(.plain).accessibilityLabel("Clear search")
                }
            }
            #if os(iOS)
            // A search field as in a system sheet, below the grabber.
            .padding(.horizontal, 12).frame(height: textScaled(40))
            .background(AcornColor.sunken, in: Capsule())
            .padding(.horizontal, 16).padding(.top, embedded ? 12 : 22).padding(.bottom, 10)
            #else
            .padding(.horizontal, 12).padding(.vertical, 10)
            #endif
            .onChange(of: query) { _, _ in highlighted = nil }
            RowDivider(inset: 0)

            HStack(spacing: 0) {
                railView
                Rectangle().fill(AcornColor.hairline).frame(width: 1)
                ScrollViewReader { proxy in
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 2) {
                            if sources.isEmpty {
                                Text("No brains are ready yet. Add an agent or an API key in Settings › Brains.")
                                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(16)
                            } else if groups.isEmpty, showsFavorites {
                                Text("No favorites yet. The star beside a model puts it here.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(16)
                            } else if groups.isEmpty {
                                Text("No model matches “\(query)”.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(16)
                            }
                            ForEach(groups, id: \.source.key) { group in
                                // One stack for each source: two providers can offer a
                                // model with the same id, and rows with the same id in
                                // one stack are drawn only once.
                                VStack(alignment: .leading, spacing: 2) {
                                    HStack(spacing: 7) {
                                        if searching || showsFavorites { BrainSourceIcon(brain: group.source.brain, size: 16) }
                                        Text(group.source.name).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary)
                                        Text(group.source.note).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                                    }
                                    .padding(.horizontal, 12).padding(.top, 8).padding(.bottom, 3)
                                    ForEach(group.rows) { row in modelRow(row).id(row.id) }
                                }
                            }
                        }
                        .padding(.vertical, 4)
                    }
                    .onChange(of: highlighted) { _, id in if let id { proxy.scrollTo(id) } }
                    #if os(iOS)
                    // In a half-height sheet the bot's model can be below the fold.
                    .onAppear {
                        if let row = rows.first(where: isCurrent) { proxy.scrollTo(row.id, anchor: .center) }
                    }
                    #endif
                }
            }
            #if os(iOS)
            // In a sheet the list takes the height the sheet has (half the
            // screen or all of it), and the options stay in view below it.
            // The question before a switch needs room, so the list gives some up.
            .frame(minHeight: asksInSheet ? 60 : 150, maxHeight: embedded ? 300 : .infinity)
            .frame(height: embedded ? 300 : nil)
            #else
            .frame(height: embedded ? 300 : 320)
            #endif

            let options = optionsForDraft
            if !options.isEmpty, !asksInSheet {
                RowDivider(inset: 0)
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(options) { option in optionRow(option) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 14).padding(.vertical, 12)
            }
            if let previewError {
                RowDivider(inset: 0)
                ErrorMessageView(previewError).padding(12)
            }
            if let pending {
                RowDivider(inset: 0)
                SwitchWarning(from: current, to: pending.brain, preview: pending.preview) {
                    self.pending = nil
                    draft = current
                    rail = Source.key(current.kind, current.sourceId ?? "")
                } confirm: {
                    self.pending = nil
                    onSelect(pending.brain)
                    onClose?()
                }
                .transition(.opacity)
            } else if botId == nil, draft.sourceId != current.sourceId || draft.kind != current.kind {
                RowDivider(inset: 0)
                HStack(spacing: 6) {
                    Image(systemName: "arrow.triangle.swap").foregroundStyle(AcornColor.accent)
                    Text(switchNote).font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
                }
                .padding(.horizontal, 12).padding(.vertical, 8)
            }
        }
        .animation(Motion.fade, value: pending?.brain)
        .onAppear {
            readFavorites()
            // As in T3 Code, the favorites open first. A settings page shows what the bot runs on.
            if !embedded, proposed == nil, !leading.isEmpty { rail = Self.favorites }
        }
        .onChange(of: rail) { readFavorites() }
        .task { if let proposed { rail = Source.key(proposed.kind, proposed.sourceId ?? ""); propose(proposed) } }
        #if os(iOS)
        // As wide as the phone. Search is a tap away: the keyboard would
        // cover half of a half-height sheet.
        .frame(maxWidth: .infinity, maxHeight: embedded ? nil : .infinity, alignment: .top)
        .background(embedded ? AcornColor.surface : AcornColor.raised)
        .presentationDragIndicator(.visible)
        #else
        .frame(width: embedded ? nil : 460)
        .frame(maxWidth: embedded ? .infinity : nil)
        // In a popover the system's own material shows.
        .background(embedded ? AcornColor.surface : .clear)
        .onAppear { if !embedded { searchFocused = true } }
        #endif
    }

    /// The question before a switch shows in a sheet that may be half high:
    /// the model's options make room for it, they can be set afterwards.
    private var asksInSheet: Bool {
        #if os(iOS)
        pending != nil && !embedded
        #else
        false
        #endif
    }

    // MARK: Rail

    private var railView: some View {
        ScrollView(.vertical, showsIndicators: false) {
            VStack(spacing: 4) {
                if store.favoritesSupported, !sources.isEmpty {
                    railButton(Self.favorites, name: "Favorites", help: "Favorites") {
                        Image(systemName: "star.fill").font(.system(size: 15)).foregroundStyle(AcornColor.amber)
                    }
                }
                ForEach(sources) { source in
                    railButton(source.key, name: source.name, help: "\(source.name) (\(source.note))") { BrainSourceIcon(brain: source.brain, size: 20) }
                }
            }
            .padding(.vertical, 8)
            .animation(Motion.quick, value: rail)
        }
        .frame(width: textScaled(50))
        .background(AcornColor.sunken.opacity(0.45))
    }

    private func railButton(_ key: String, name: String, help: String, @ViewBuilder icon: () -> some View) -> some View {
        let selected = !searching && key == rail
        return Button {
            rail = key
            query = ""
            highlighted = nil
            Haptics.selection()
        } label: {
            icon()
                .frame(width: textScaled(34), height: textScaled(34))
                .background(selected ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
                .overlay(alignment: .leading) {
                    if selected {
                        Capsule().fill(AcornColor.accent).frame(width: 3, height: 18).offset(x: -6)
                            .matchedGeometryEffect(id: "bar", in: railSpace)
                    }
                }
                .overlay(alignment: .bottomTrailing) {
                    // The source the bot uses now.
                    if key == Source.key(current.kind, current.sourceId ?? "") {
                        Circle().fill(AcornColor.moss).frame(width: 6, height: 6)
                            .overlay(Circle().strokeBorder(AcornColor.raised, lineWidth: 1)).offset(x: -4, y: -4)
                    }
                }
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(help)
        .accessibilityLabel(name)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("brain.source.\(key.split(separator: ":", maxSplits: 1).last ?? "")")
    }

    // MARK: Rows

    private func move(_ delta: Int, in rows: [Row]) -> KeyPress.Result {
        guard !rows.isEmpty else { return .ignored }
        let from = rows.firstIndex { $0.id == highlighted } ?? rows.firstIndex { isCurrent($0) } ?? (delta > 0 ? -1 : rows.count)
        highlighted = rows[min(max(from + delta, 0), rows.count - 1)].id
        return .handled
    }

    private func isCurrent(_ row: Row) -> Bool {
        current.kind == row.source.kind && current.sourceId == row.source.id && current.model == row.model?.id
    }

    /// Switches, or asks first when the bot would lose part of its session.
    private func propose(_ brain: Brain, closes: Bool = false) {
        draft = brain
        previewError = nil
        guard let botId, !brain.sameSource(as: current) else {
            pending = nil
            onSelect(brain)
            if closes { onClose?() }
            return
        }
        Task {
            do {
                let preview = try await store.previewSwitch(botId: botId, to: brain)
                guard draft == brain else { return }   // another one was picked meanwhile
                if let preview, preview.losesContext { pending = (brain, preview); return }
                pending = nil
                onSelect(brain)
                if closes { onClose?() }
            } catch { previewError = AcornError.from(error) }
        }
    }

    private func choose(_ row: Row, closes: Bool = false) {
        var b = row.brain
        // Keep options that the new model also has.
        if let opts = row.model?.options, let old = draft.options {
            let kept = old.filter { kv in opts.contains { $0.id == kv.key && $0.values.contains(kv.value) } }
            b.options = kept.isEmpty ? nil : kept
        }
        if !showsFavorites { rail = row.source.key }
        Haptics.selection()
        propose(b, closes: closes)
    }

    func modelRow(_ row: Row) -> some View {
        let model = row.model
        let selected = isCurrent(row)
        let waits = pending.map { $0.brain.sourceId == row.source.id && $0.brain.kind == row.source.kind && $0.brain.model == model?.id } ?? false
        let canMark = model != nil && store.favoritesSupported, isFavorite = store.isFavorite(row.brain)
        return Button { choose(row) } label: {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 1) {
                    Text(model?.name ?? "Default model").font(.acornBody).foregroundStyle(AcornColor.ink).lineLimit(1)
                    if let d = model?.description, !d.isEmpty {
                        Text(d).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                if let ctx = model?.contextWindow { Text("\(ctx.compact) ctx").font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).fixedSize() }
                Image(systemName: "checkmark").font(.system(size: 11, weight: .bold)).foregroundStyle(AcornColor.accent).opacity(selected ? 1 : 0)
                if canMark { Color.clear.frame(width: textScaled(Self.starSize), height: 1) }
            }
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(selected ? AcornColor.accentSoft : (waits ? AcornColor.amber.opacity(0.14) : highlighted == row.id ? AcornColor.sunken : .clear), in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
            .padding(.horizontal, 4)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .overlay(alignment: .trailing) {
            if canMark {
                // In the favorites every row has the star: there it shows only under the pointer.
                let shows = PlatformTouch.isTouch || hovered == row.id || !showsFavorites
                Button { mark(row, !isFavorite) } label: {
                    Image(systemName: isFavorite ? "star.fill" : "star").foregroundStyle(isFavorite ? AcornColor.amber : AcornColor.inkTertiary)
                }
                .buttonStyle(.acornIcon(size: Self.starSize))
                .opacity(shows ? 1 : 0)
                .help(Self.markTitle(isFavorite))
                .accessibilityLabel("\(Self.markTitle(isFavorite)): \(model?.name ?? "")")
                .accessibilityIdentifier("brain.favorite.\(row.id)")
                .padding(.trailing, 9)
            }
        }
        .onHover { inside in if inside { hovered = row.id } else if hovered == row.id { hovered = nil } }
        .contextMenu {
            if canMark { Button(Self.markTitle(isFavorite), systemImage: isFavorite ? "star.slash" : "star") { mark(row, !isFavorite) } }
        }
    }

    #if os(iOS)
    private static let starSize: CGFloat = 34
    #else
    private static let starSize: CGFloat = 24
    #endif

    private static func markTitle(_ isFavorite: Bool) -> String { isFavorite ? "Remove from Favorites" : "Add to Favorites" }

    private func mark(_ row: Row, _ on: Bool) {
        previewError = nil
        Haptics.selection()
        Task { do { try await store.setFavorite(row.brain, on) } catch { previewError = AcornError.from(error) } }
    }

    // MARK: Options

    var optionsForDraft: [ModelOption] {
        guard let model = draft.model else { return [] }
        return store.models(for: draft).first { $0.id == model }?.options ?? []
    }

    private func set(_ option: ModelOption, to value: String) {
        var o = draft.options ?? [:]
        o[option.id] = value
        draft.options = o
        Haptics.selection()
        if let waiting = pending { pending = (draft, waiting.preview) } else { propose(draft) }
    }

    @ViewBuilder private func optionRow(_ option: ModelOption) -> some View {
        let value = draft.options?[option.id] ?? option.default
        if let level = BrainLevel(option: option, value: draft.options?[option.id]) {
            #if os(iOS)
            // The name and "Default" above, the slider across the whole
            // width: beside a label column the end names ran off the screen.
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Text(option.name).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                    Spacer()
                    if let automatic = level.automatic {
                        Button { set(option, to: automatic) } label: { Chip(Self.optionLabel(automatic), isOn: level.index == nil).fixedSize() }
                            .buttonStyle(.plain)
                    }
                }
                LevelSlider(values: level.values, index: level.index) { set(option, to: $0) }
                    .accessibilityLabel(option.name)
                    .accessibilityIdentifier("brain.option.\(option.id)")
            }
            #else
            HStack(alignment: .top, spacing: 8) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(option.name).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                    if let automatic = level.automatic {
                        Button { set(option, to: automatic) } label: { Chip(Self.optionLabel(automatic), isOn: level.index == nil).fixedSize() }
                            .buttonStyle(.plain)
                            .help("Let the agent choose")
                    }
                }
                .frame(width: textScaled(76), alignment: .leading)
                LevelSlider(values: level.values, index: level.index) { set(option, to: $0) }
                    .accessibilityLabel(option.name)
                    .accessibilityIdentifier("brain.option.\(option.id)")
            }
            #endif
        } else if let (off, on) = Self.switchValues(option.values) {
            HStack(spacing: 8) {
                Text(option.name).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                Spacer()
                Toggle(option.name, isOn: Binding(get: { value == on }, set: { set(option, to: $0 ? on : off) }))
                    .labelsHidden().toggleStyle(.switch).controlSize(.small).tint(AcornColor.moss)
                    .accessibilityIdentifier("brain.option.\(option.id)")
            }
        } else {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(option.name).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary).frame(width: textScaled(76), alignment: .leading)
                FlowLayout(spacing: 4) {
                    ForEach(option.values, id: \.self) { v in
                        Button { set(option, to: v) } label: { Chip(Self.optionLabel(v), isOn: value == v).fixedSize() }
                            .buttonStyle(.plain)
                    }
                }
            }
        }
    }

    /// The off and on value of an option that is a switch, whatever order the agent lists them in.
    static func switchValues(_ values: [String]) -> (off: String, on: String)? {
        let off: Set<String> = ["false", "off", "disabled", "no"], on: Set<String> = ["true", "on", "enabled", "yes"]
        guard values.count == 2, let no = values.first(where: { off.contains($0.lowercased()) }),
              let yes = values.first(where: { on.contains($0.lowercased()) }) else { return nil }
        return (no, yes)
    }

    /// "xhigh" → "X-High", "ultrathink" → "Ultrathink".
    static func optionLabel(_ value: String) -> String {
        switch value.lowercased() {
        case "xhigh", "x-high", "extra-high": return "X-High"
        case "true": return "On"
        case "false": return "Off"
        default: return value.capitalized
        }
    }
}
