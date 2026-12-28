import SwiftUI

enum CustomVoiceEntry {
    static let tag = "acorn.custom-voice.add"

    static func offered(by provider: String) -> Bool { provider == VoiceProvider.elevenLabs }
}

struct CustomVoiceOption: View {
    var body: some View {
        Divider()
        Text("Add Custom Voice…").tag(CustomVoiceEntry.tag)
    }
}

struct CustomVoiceSheet: View {
    var added: (VoiceOption) -> Void
    var removed: (VoiceOption) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var pasted = ""
    @State private var custom: [VoiceOption]
    @State private var saver = SheetSaver()
    @State private var removeError: AcornError?

    init(voices: [VoiceOption], added: @escaping (VoiceOption) -> Void, removed: @escaping (VoiceOption) -> Void) {
        self.added = added
        self.removed = removed
        _custom = State(initialValue: voices.filter(\.isCustom))
    }

    private var voice: String { pasted.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        SheetScaffold(String(localized: "Custom Voices"), size: CGSize(width: 480, height: custom.isEmpty ? 300 : 460),
                      confirm: SheetConfirm(String(localized: "Add"), disabled: voice.isEmpty || saver.isSaving, action: add)) {
            Form {
                Section {
                    TextField("Voice ID or link", text: $pasted, prompt: Text(verbatim: "JBFqnCBsd6RMkjVDRZzb"))
                        .onSubmit(add)
                        .accessibilityIdentifier("voice.custom.pasted")
                } footer: {
                    Text("Paste the ID or link of any public ElevenLabs voice. Your ElevenLabs account stays unchanged.")
                }
                if let error = saver.error ?? removeError { Section { ErrorMessageView(error) } }
                if !custom.isEmpty {
                    Section("Added voices") {
                        ForEach(custom) { v in
                            HStack(spacing: Space.s) {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(verbatim: v.name)
                                    if let words = v.words { Text(verbatim: words).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                                }
                                Spacer(minLength: Space.s)
                                Button { remove(v) } label: { Image(systemName: "trash") }
                                    .buttonStyle(.acornIcon(size: 26))
                                    .help("Remove \(v.name)")
                                    .accessibilityLabel("Remove \(v.name)")
                                    .accessibilityIdentifier("voice.custom.remove")
                            }
                        }
                    }
                }
            }
            .formStyle(.grouped)
            .autocorrectionDisabled()
        }
    }

    private func add() {
        guard !voice.isEmpty else { return }
        removeError = nil
        saver.save(then: { Haptics.success(); dismiss() }) {
            added(try await store.api.addCustomVoice(voice))
        }
    }

    private func remove(_ v: VoiceOption) {
        removeError = nil
        Task {
            do {
                try await store.api.removeCustomVoice(v.id)
                custom.removeAll { $0.id == v.id }
                removed(v)
            } catch { removeError = AcornError.from(error) }
        }
    }
}
