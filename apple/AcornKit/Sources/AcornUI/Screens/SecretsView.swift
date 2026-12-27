import SwiftUI

/// Settings › Secrets: names and hints only; values are write-only.
struct SecretsView: View {
    @Environment(AcornStore.self) private var store
    @State private var editing: SecretEditRequest?
    @State private var query = ""

    struct SecretEditRequest: Identifiable {
        var secret: Secret?
        var id: String { secret?.id ?? "new" }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if store.secrets.isEmpty {
                EmptyStateView(symbol: "key", title: String(localized: "No secrets yet"), message: String(localized: "Store API keys, passwords, and tokens for your bots.")) {
                    Button("New Secret") { editing = SecretEditRequest(secret: nil) }.buttonStyle(.acornPrimary(small: true))
                }
                .frame(minHeight: 280)
            } else {
                HStack(spacing: Space.s) {
                    Button { editing = SecretEditRequest(secret: nil) } label: { Label("New Secret", systemImage: "plus") }
                        .buttonStyle(.acornPrimary(small: true)).fixedSize()
                    if store.secrets.count > 12 { SearchField(String(localized: "Find a secret"), text: $query) }
                }
                let filter = AccessFilter(query: query), list = store.secrets.filter { filter.matches(.secret($0.id), store) }
                SettingsGroup(footer: String(localized: "Encrypted on the server. Bots reference `{{secret:GITHUB_TOKEN}}` and the server substitutes the value.")) {
                    if list.isEmpty { Text("No matching secrets.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).groupRow(vertical: 12) }
                    ForEach(Array(list.enumerated()), id: \.element.id) { idx, s in
                        if idx > 0 { RowDivider(inset: 54) }
                        Button { editing = SecretEditRequest(secret: s) } label: { SecretRow(secret: s) }.buttonStyle(.acornRow)
                    }
                }
            }
        }
        .task { await store.refreshSecrets() }
        .sheet(item: $editing) { req in SecretEditor(secret: req.secret) }
    }
}

struct SecretRow: View {
    var secret: Secret
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 12) {
            SymbolTile("key.fill", tint: AcornColor.amber, size: 30)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 8) {
                    Text(secret.name).font(.acornMono.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    Text(secret.valueHint).font(.acornMono).foregroundStyle(AcornColor.inkTertiary)
                }
                Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
            Spacer(minLength: Space.s)
            BotFaces(bots: store.bots(with: .secret(secret.id)), isAll: store.isEverybodys(.secret(secret.id)))
            RowChevron()
        }
        .groupRow(vertical: 10)
        .contentShape(Rectangle())
        .settingsMark(secret.name)
    }

    var detail: String {
        var p: [String] = []
        // The count comes first: a long label is cut at its end.
        if secret.useCount > 0 { p.append(String(localized: "Used \(secret.useCount.formatted())×")) }
        if !secret.label.isEmpty, secret.label != secret.name { p.append(secret.label) }
        return p.isEmpty ? String(localized: "Not used yet") : p.joined(separator: " · ")
    }
}

struct SecretEditor: View {
    var secret: Secret?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.undoHost) private var undoHost
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var label = ""
    @State private var value = ""
    @State private var description = ""
    @State private var botIds: [String]? = nil
    @State private var saving = false
    @State private var error: AcornError?

    var normalizedName: String {
        name.uppercased().replacingOccurrences(of: " ", with: "_").replacingOccurrences(of: "-", with: "_").filter { $0.isLetter || $0.isNumber || $0 == "_" }
    }

    var body: some View {
        SheetScaffold(secret?.name ?? String(localized: "New Secret"), size: CGSize(width: 500, height: secret == nil ? 440 : 560),
                      confirm: SheetConfirm(String(localized: "Save"), disabled: normalizedName.isEmpty || (secret == nil && value.isEmpty) || saving, action: save)) {
            Form {
                Section {
                    TextField("Name", text: $name, prompt: Text("GITHUB_TOKEN"))
                        .font(.acornMono)
                        .autocorrectionDisabled()
                        #if os(iOS)
                        .textInputAutocapitalization(.characters)
                        #endif
                        .disabled(secret != nil)
                    TextField("Label", text: $label, prompt: Text("GitHub personal token"))
                    SecureField(secret == nil ? "Value" : "New value", text: $value, prompt: Text(secret.map { String(localized: "Leave empty to keep \($0.valueHint)") } ?? String(localized: "Paste the value")))
                        .font(.acornMono)
                    FormTextArea(String(localized: "Notes for bots"), text: $description, prompt: String(localized: "Read-only token for the acme org"), lines: 1...4)
                } footer: {
                    if !name.isEmpty && normalizedName != name { Text("Saved as \(normalizedName)").font(.acornMono) }
                    else { Text("Values are write-only and can’t be viewed after saving.") }
                }
                Section("Allowed bots") { if let secret { AccessToggles(item: .secret(secret.id)) } else { BotAccessPicker(botIds: $botIds) } }
                if let error { Section { ErrorMessageView(error) } }
                if let secret {
                    Section {
                        LabeledContent("Last used", value: secret.lastUsedAt?.formatted(.relative(presentation: .named)) ?? String(localized: "Never"))
                        Button("Delete Secret", role: .destructive) {
                            Task { do { try await app.delete(.secret(secret), host: undoHost); dismiss() } catch { self.error = AcornError.from(error) } }
                        }
                        .tint(AcornColor.rust)
                    }
                }
            }
            .formStyle(.grouped)
            .onAppear {
                if let s = secret {
                    name = s.name; label = s.label; description = s.description; botIds = s.botIds
                }
            }
        }
    }

    func save() {
        saving = true
        Task {
            do {
                try await store.saveSecret(id: secret?.id, SecretInput(name: normalizedName, label: label, value: value.isEmpty ? nil : value,
                                                                     description: description,
                                                                     // The switches of an existing one are saved by themselves.
                                                                     botIds: secret.map { s in store.secrets.first { $0.id == s.id }?.botIds } ?? botIds))
                value = ""
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}
