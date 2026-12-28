import AcornSpeech
import SwiftUI

@MainActor
@Observable
final class ComposerDictation {
    private(set) var draft: DictationDraft?
    private(set) var finished: DictationDraft?
    private(set) var problem: SpeechProblem?

    var isOn: Bool { draft != nil }
    var showsBar: Bool { isOn || finished != nil }
    var original: String? { draft?.original }

    @ObservationIgnored private var write: ((String, Int) -> Void)?
    @ObservationIgnored private var hide: Task<Void, Never>?

    func start(text: String, cursor: Int?, center: SpeechCenter, store: AcornStore, write: @escaping (String, Int) -> Void) {
        guard !isOn else { return }
        hide?.cancel()
        finished = nil
        problem = nil
        self.write = write
        draft = DictationDraft(text: text, cursor: cursor)
        Haptics.tap()
        center.dictate(store, onText: { [weak self] in self?.heard($0) }, onEnd: { [weak self] in self?.ended($0) })
    }

    func stop(_ center: SpeechCenter) async {
        guard isOn else { return }
        Haptics.soft()
        await center.stopDictation()
    }

    func discard(_ center: SpeechCenter) {
        guard let d = draft else { return undo() }
        draft = nil
        center.cancelDictation()
        write?(d.original, d.prefix.utf16.count)
        Haptics.soft()
    }

    func leave(_ center: SpeechCenter) {
        if isOn { center.cancelDictation() }
        clear()
    }

    func undo() {
        guard let d = finished else { return }
        clear()
        write?(d.original, d.prefix.utf16.count)
    }

    func clear() {
        hide?.cancel()
        finished = nil
        problem = nil
    }

    func restart(center: SpeechCenter, store: AcornStore) {
        guard isOn, let write else { return }
        Task {
            await stop(center)
            guard let d = finished else { return }
            start(text: d.text, cursor: d.cursor, center: center, store: store, write: write)
        }
    }

    func textChanged(to new: String, center: SpeechCenter) {
        if draft != nil {
            guard draft?.text != new else { return }
            if draft?.edited(to: new) == true { Task { await stop(center) } }
        } else if let f = finished, f.text != new {
            clear()
        }
    }

    func status(_ phase: Dictation.Phase) -> String {
        switch phase {
        case .idle: String(localized: "Getting ready…")
        case .preparing(let step): step
        case .listening: draft?.words.isEmpty == false ? String(localized: "Listening…") : String(localized: "Listening. Go ahead.")
        case .finishing: String(localized: "Writing the last words…")
        }
    }

    private func heard(_ words: String) {
        guard var d = draft, !d.isFrozen else { return }
        d.say(words)
        draft = d
        write?(d.text, d.cursor)
    }

    private func ended(_ p: SpeechProblem?) {
        guard let d = draft else { return }
        draft = nil
        problem = p
        if p != nil {
            hide = Task { [weak self] in
                try? await Task.sleep(for: .seconds(30))
                if !Task.isCancelled { self?.problem = nil }
            }
        }
        guard !d.words.isEmpty, !d.isFrozen else { return }
        finished = d
        hide?.cancel()
        hide = Task { [weak self] in
            try? await Task.sleep(for: .seconds(12))
            if !Task.isCancelled { self?.finished = nil; self?.problem = nil }
        }
    }
}

struct DictationSlot: View {
    var state: ComposerDictation

    var body: some View {
        if let problem = state.problem { ErrorMessageView(AcornError(problem)).transition(.opacity) }
        #if os(macOS)
        if state.showsBar {
            DictationBar(state: state, center: .shared)
                .acornFloating()
                .transition(.reveal)
        }
        #endif
    }
}

extension View {
    func hostsDictation(_ state: ComposerDictation, chat: String, token: Int, toggle: @escaping () -> Void) -> some View {
        animation(Motion.standard, value: state.showsBar)
            .animation(Motion.fade, value: state.problem == nil)
            .onChange(of: token) { toggle() }
            .onChange(of: chat) { state.leave(.shared) }
            .onDisappear { state.leave(.shared) }
    }
}

#if os(macOS)
struct DictationBar: View {
    var state: ComposerDictation
    var center: SpeechCenter

    var body: some View {
        HStack(spacing: 10) {
            if state.isOn {
                running
            } else if let done = state.finished {
                Image(systemName: "text.badge.checkmark").font(.system(size: 13, weight: .semibold)).foregroundStyle(AcornColor.moss)
                    .frame(width: textScaled(24))
                Text(done.count == 1 ? "1 word added. Nothing is sent." : "\(done.count) words added. Nothing is sent.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button("Undo") { state.undo() }
                    .buttonStyle(.acornSecondary(small: true))
                    .help("Take the dictated words out again")
                    .accessibilityLabel("Undo dictation")
                    .accessibilityIdentifier("dictation.undo")
            }
        }
        .padding(.leading, 12).padding(.trailing, 6)
        .frame(minHeight: textScaled(40))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("dictation-bar")
    }

    @ViewBuilder private var running: some View {
        let phase = center.dictation.phase
        DictationSign(center: center)
        VStack(alignment: .leading, spacing: 1) {
            Text(state.status(phase)).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                .accessibilityAddTraits(.updatesFrequently)
            sourceMenu
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        Button("Cancel") { state.discard(center) }
            .buttonStyle(.acornSecondary(small: true))
            .help("Stop and take the words out again")
            .accessibilityLabel("Cancel dictation")
            .accessibilityIdentifier("dictation.cancel")
        Button("Done") { Task { await state.stop(center) } }
            .buttonStyle(.acornPrimary(small: true))
            .disabled(phase == .finishing)
            .help("Stop. The words stay in the message (esc)")
            .accessibilityLabel("Stop dictation")
            .accessibilityIdentifier("dictation.done")
    }

    private var source: String {
        let language = DictationLanguage.short(center.language)
        return center.dictation.phase == .listening ? "\(center.devices.usedName(.input)) · \(language)" : language
    }

    private var sourceMenu: some View {
        DictationSourceMenu(state: state, center: center) {
            HStack(spacing: 3) {
                Text(center.devices.notice ?? source)
                    .lineLimit(1)
                PopUpChevron()
            }
            .font(.acornCaption).foregroundStyle(center.devices.notice == nil ? AcornColor.inkSecondary : AcornColor.amber)
            .contentShape(Rectangle())
        }
    }
}
#else
struct DictationLine: View {
    var state: ComposerDictation
    var center: SpeechCenter
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        let phase = center.dictation.phase
        HStack(spacing: 8) {
            if state.isOn { content(phase) }
        }
        .frame(maxWidth: .infinity, minHeight: textScaled(24), alignment: .leading)
        .animation(Motion.fade, value: phase)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("dictation-bar")
    }

    @ViewBuilder private func content(_ phase: Dictation.Phase) -> some View {
        DictationSign(center: center)
            .accessibilityElement()
            .accessibilityLabel(state.status(phase))
            .accessibilityAddTraits(.updatesFrequently)
        if phase == .listening {
            source.transition(.swap)
        } else {
            Text(state.status(phase)).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
                .accessibilityHidden(true)
                .transition(.swap)
        }
    }

    private var source: some View {
        DictationSourceMenu(state: state, center: center) {
            HStack(spacing: 4) {
                if let notice = center.devices.notice {
                    Text(notice).foregroundStyle(AcornColor.amber).lineLimit(2).multilineTextAlignment(.leading)
                } else {
                    Text(center.devices.usedName(.input)).lineLimit(1)
                    if !typeSize.isAccessibilitySize {
                        Text(verbatim: "· \(DictationLanguage.short(center.language))").lineLimit(1).layoutPriority(1)
                    }
                }
                PopUpChevron()
            }
            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            .frame(minHeight: textScaled(24))
            .contentShape(Rectangle().inset(by: -10))
        }
        .fixedSize(horizontal: false, vertical: true)
    }
}
#endif

private struct DictationSign: View {
    var center: SpeechCenter

    var body: some View {
        Group {
            switch center.dictation.phase {
            case .listening: MicrophoneLevel { center.dictation.level }
            default: ProgressView().controlSize(.small)
            }
        }
        .frame(width: textScaled(24))
    }
}

private struct DictationSourceMenu<Label: View>: View {
    var state: ComposerDictation
    var center: SpeechCenter
    @ViewBuilder var label: Label
    @Environment(AcornStore.self) private var store

    var body: some View {
        Menu {
            AudioDeviceChoices(.input, devices: center.devices).pickerStyle(.inline)
            Picker("Language", selection: Binding(get: { center.language }, set: { l in
                guard l != center.language else { return }
                center.language = l
                state.restart(center: center, store: store)
            })) {
                ForEach(DictationLanguage.quick(current: center.language)) { l in Text(l.name).tag(l.id) }
            }
            .pickerStyle(.inline)
        } label: { label }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .help("Change the microphone or the language")
        .accessibilityLabel("Microphone and language")
        .accessibilityValue("\(center.devices.usedName(.input)), \(DictationLanguage.name(center.language))")
        .accessibilityIdentifier("dictation.source")
    }
}

struct MicrophoneLevel: View {
    var read: () -> Double
    private static let shape: [CGFloat] = [0.45, 0.75, 1, 0.7, 0.5]

    var body: some View {
        let level = CGFloat(read())
        HStack(spacing: 2.5) {
            ForEach(Self.shape.indices, id: \.self) { i in
                Capsule().fill(AcornColor.accent)
                    .frame(width: 2.5, height: 4 + 16 * level * Self.shape[i])
            }
        }
        .frame(width: textScaled(24), height: textScaled(22))
        .animation(Motion.fade, value: level)
        .accessibilityHidden(true)
    }
}

struct DictationLanguage: Identifiable, Hashable {
    var id: String
    var name: String

    static func name(_ id: String) -> String {
        let l = id.isEmpty ? Locale.preferredLanguages.first ?? "en" : id
        return Locale.current.localizedString(forIdentifier: l) ?? l
    }

    static func short(_ id: String) -> String {
        let l = Locale(identifier: id.isEmpty ? Locale.preferredLanguages.first ?? "en" : id)
        return l.language.languageCode.flatMap { Locale.current.localizedString(forLanguageCode: $0.identifier) } ?? name(id)
    }

    static let automatic = DictationLanguage(id: "", name: String(localized: "Automatic · \(name(""))"))

    static func quick(current: String) -> [DictationLanguage] {
        var ids = Locale.preferredLanguages.dropFirst().prefix(5).map { $0 }
        if !current.isEmpty, !ids.contains(current) { ids.insert(current, at: 0) }
        return [automatic] + ids.map { DictationLanguage(id: $0, name: name($0)) }
    }

    static func all(current: String) async -> [DictationLanguage] {
        var list = await Dictation.languages().map { DictationLanguage(id: $0.identifier(.bcp47), name: name($0.identifier)) }
        if !current.isEmpty, !list.contains(where: { $0.id == current }) { list.insert(.init(id: current, name: name(current)), at: 0) }
        return [automatic] + list
    }
}

struct DictateButton: View {
    var isOn: Bool
    var action: () -> Void

    var body: some View {
        #if os(macOS)
        Button(action: action) {
            Image(systemName: isOn ? "mic.fill" : "mic").foregroundStyle(isOn ? AcornColor.accent : AcornColor.inkSecondary)
        }
        .buttonStyle(.acornIcon(size: 30))
        .help(AppAction.dictate.hint(isOn ? String(localized: "Stop dictation") : String(localized: "Dictate")))
        .accessibilityLabel(isOn ? "Stop dictation" : "Dictate")
        .accessibilityIdentifier("composer.dictate")
        #else
        Button(action: action) {
            Image(systemName: isOn ? "mic.fill" : "mic").font(.system(size: 17))
                .foregroundStyle(isOn ? AcornColor.accent : AcornColor.inkSecondary)
                .frame(width: textScaled(26), height: textScaled(24))
                .contentShape(Rectangle().inset(by: -8))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(isOn ? "Stop dictation" : "Dictate")
        .accessibilityIdentifier("composer.dictate")
        #endif
    }
}
