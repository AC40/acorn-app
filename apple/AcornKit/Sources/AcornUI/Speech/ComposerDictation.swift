import AcornSpeech
import SwiftUI

/// Dictation in one message field: starts and stops it, puts the words at the
/// cursor while they come, and can take them out again. It never sends.
@MainActor
@Observable
final class ComposerDictation {
    /// The field with the words so far, while dictation runs.
    private(set) var draft: DictationDraft?
    /// The same after it ended, until the user goes on typing: for Undo.
    private(set) var finished: DictationDraft?
    private(set) var problem: SpeechProblem?

    var isOn: Bool { draft != nil }
    /// Something to show above the field.
    var showsBar: Bool { isOn || finished != nil }
    /// The field without the dictated words (see `ComposerTextView.dictating`).
    var original: String? { draft?.original }

    @ObservationIgnored private var write: ((String, Int) -> Void)?
    @ObservationIgnored private var hide: Task<Void, Never>?

    /// `write` puts a text and a cursor (UTF-16) into the field.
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

    /// Stops listening. Returns when the last words are in the field.
    func stop(_ center: SpeechCenter) async {
        guard isOn else { return }
        Haptics.soft()
        await center.stopDictation()
    }

    /// Stops and takes the words out again.
    func discard(_ center: SpeechCenter) {
        guard let d = draft else { return undo() }
        draft = nil
        center.cancelDictation()
        write?(d.original, d.prefix.utf16.count)
        Haptics.soft()
    }

    /// The field goes away: the words stay in the draft.
    func leave(_ center: SpeechCenter) {
        if isOn { center.cancelDictation() }
        clear()
    }

    /// Takes the dictated words out after it ended.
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

    /// Goes on in another language or with other settings.
    func restart(center: SpeechCenter, store: AcornStore) {
        guard isOn, let write else { return }
        Task {
            await stop(center)
            guard let d = finished else { return }
            start(text: d.text, cursor: d.cursor, center: center, store: store, write: write)
        }
    }

    /// The text of the field changed, by the user or by the words.
    func textChanged(to new: String, center: SpeechCenter) {
        if draft != nil {
            guard draft?.text != new else { return }
            // The user changed the words themselves: stop, or the next words
            // would undo what they typed.
            if draft?.edited(to: new) == true { Task { await stop(center) } }
        } else if let f = finished, f.text != new {
            clear()
        }
    }

    /// What it does now, in words.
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
            // Long enough to read it and to open the settings.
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

/// What dictation shows above the field: a problem and, on the Mac, its bar.
/// On the iPhone the field itself becomes the bar (see `ComposerPhoneBar`).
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
    /// Starts dictation on its command, and ends it when the field goes away.
    func hostsDictation(_ state: ComposerDictation, chat: String, token: Int, toggle: @escaping () -> Void) -> some View {
        animation(Motion.standard, value: state.showsBar)
            .animation(Motion.fade, value: state.problem == nil)
            .onChange(of: token) { toggle() }
            .onChange(of: chat) { state.leave(.shared) }
            .onDisappear { state.leave(.shared) }
    }
}

#if os(macOS)
/// Above the message field while the user dictates, and for a moment after.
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
/// The line under the words in the message field while the user dictates: the
/// sound, and the microphone with the language. Cancel and Done are the round
/// buttons beside the field.
struct DictationLine: View {
    var state: ComposerDictation
    var center: SpeechCenter
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        let phase = center.dictation.phase
        HStack(spacing: 8) {
            // While the line fades out after the end, it must not say "Getting ready…".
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
            // The iPhone names no microphone before the user allows it.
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
                    // A long name of a headset gives way, the language stays. With very
                    // large text there is room for one of them; the menu has both.
                    Text(center.devices.usedName(.input)).lineLimit(1)
                    if !typeSize.isAccessibilitySize {
                        Text(verbatim: "· \(DictationLanguage.short(center.language))").lineLimit(1).layoutPriority(1)
                    }
                }
                PopUpChevron()
            }
            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            .frame(minHeight: textScaled(24))
            // A finger needs more than the words.
            .contentShape(Rectangle().inset(by: -10))
        }
        .fixedSize(horizontal: false, vertical: true)
    }
}
#endif

/// The sound while it listens, else that it works.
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

/// Which microphone and language, and a way to change them.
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

/// Five bars that follow the microphone. They move only with the sound.
struct MicrophoneLevel: View {
    /// Read here, so that only the bars draw again.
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

/// A language to write down.
struct DictationLanguage: Identifiable, Hashable {
    /// BCP 47; "" is the device's.
    var id: String
    var name: String

    static func name(_ id: String) -> String {
        let l = id.isEmpty ? Locale.preferredLanguages.first ?? "en" : id
        return Locale.current.localizedString(forIdentifier: l) ?? l
    }

    /// Without the country, for the narrow bar. The menu names it.
    static func short(_ id: String) -> String {
        let l = Locale(identifier: id.isEmpty ? Locale.preferredLanguages.first ?? "en" : id)
        return l.language.languageCode.flatMap { Locale.current.localizedString(forLanguageCode: $0.identifier) } ?? name(id)
    }

    static let automatic = DictationLanguage(id: "", name: String(localized: "Automatic · \(name(""))"))

    /// The user's own languages, for the menu in the bar.
    static func quick(current: String) -> [DictationLanguage] {
        var ids = Locale.preferredLanguages.dropFirst().prefix(5).map { $0 }
        if !current.isEmpty, !ids.contains(current) { ids.insert(current, at: 0) }
        return [automatic] + ids.map { DictationLanguage(id: $0, name: name($0)) }
    }

    /// Everything this device can write down.
    static func all(current: String) async -> [DictationLanguage] {
        var list = await Dictation.languages().map { DictationLanguage(id: $0.identifier(.bcp47), name: name($0.identifier)) }
        if !current.isEmpty, !list.contains(where: { $0.id == current }) { list.insert(.init(id: current, name: name(current)), at: 0) }
        return [automatic] + list
    }
}

/// The microphone button in the message field.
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
                // A finger needs more than the picture.
                .contentShape(Rectangle().inset(by: -8))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(isOn ? "Stop dictation" : "Dictate")
        .accessibilityIdentifier("composer.dictate")
        #endif
    }
}
