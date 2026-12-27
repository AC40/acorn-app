import SwiftUI

/// Settings › Server › Addresses: the ways to the same server, from
/// home and from elsewhere.
struct ServerAddressSettings: View {
    @Environment(AcornStore.self) private var store
    @State private var adds = false

    var body: some View {
        SettingsGroup(footer: String(localized: "Automatically switches to a working address when your network changes.")) {
            ForEach(store.allAddresses, id: \.self) { url in
                AddressRow(url: url, isOnly: store.allAddresses.count == 1)
                RowDivider(inset: 52)
            }
            AddRow(String(localized: "Add Address")) { adds = true }.accessibilityIdentifier("addresses.add")
        }
        .animation(Motion.standard, value: store.allAddresses)
        .sheet(isPresented: $adds) { AddAddressSheet() }
    }

    static func isTailscale(_ url: URL) -> Bool {
        let host = url.host()?.lowercased() ?? "", n = host.split(separator: ".").compactMap { Int($0) }
        return host.hasSuffix(".ts.net") || (n.count == 4 && n[0] == 100 && (64...127).contains(n[1]))
    }
    /// A long address goes to the next line after a dot. By itself iOS put in a
    /// hyphen, which looked like a part of the address.
    static func breaksAtDots(_ address: String) -> String { address.replacingOccurrences(of: ".", with: ".\u{200B}") }
    static func place(_ url: URL) -> String {
        if ["localhost", "127.0.0.1"].contains(url.host() ?? "") { return String(localized: "This computer") }
        return isTailscale(url) ? "Tailscale" : ServerAddress.isPrivate(url.absoluteString) ? String(localized: "Home network") : String(localized: "Internet")
    }
    static func symbol(_ url: URL) -> String {
        isTailscale(url) ? "point.3.connected.trianglepath.dotted" : ServerAddress.isPrivate(url.absoluteString) ? "house" : "globe"
    }
}

private struct AddressRow: View {
    var url: URL
    /// The last one stays: without it the server is lost.
    var isOnly: Bool
    @Environment(AcornStore.self) private var store
    @State private var asks = false

    var body: some View {
        let name = ServerAddress.display(url)
        SettingsRow(icon: ServerAddressSettings.symbol(url), title: ServerAddressSettings.breaksAtDots(name), subtitle: place) {
            if !isOnly {
                Button("Remove…") { asks = true }.buttonStyle(.acornSecondary(small: true)).keepsOneLine()
                    .accessibilityLabel("Remove \(name)")
                    .confirmationDialog("Remove \(name)?", isPresented: $asks, titleVisibility: .visible) {
                        Button("Remove", role: .destructive) { store.removeAddress(url) }
                    } message: {
                        Text("Removes this address from this device. You stay signed in.")
                    }
            }
        }
    }

    /// "In use" stands here and not beside the address: a phone has no room for both.
    private var place: String {
        let place = ServerAddressSettings.place(url)
        return url == store.addressInUse && store.streamState == .connected ? place + " · " + String(localized: "In use") : place
    }
}

struct AddAddressSheet: View {
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var working = false
    @State private var error: AcornError?

    init(text: String = "", error: AcornError? = nil) {
        _text = State(initialValue: text)
        _error = State(initialValue: error)
    }

    var body: some View {
        SheetScaffold(String(localized: "Add Address"), size: CGSize(width: 480, height: 360),
                      confirm: SheetConfirm(working ? String(localized: "Checking…") : String(localized: "Add"), disabled: working || text.trimmed.isEmpty, action: add)) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let error { ErrorMessageView(error).transition(.reveal) }
                    SettingsGroup(footer: String(localized: "Another address for this server (e.g., for remote access). Must be reachable now so Acorn can verify it.")) {
                        LabeledField(String(localized: "Address")) {
                            TextField("Address", text: $text, prompt: Text("https://acorn.example.com").foregroundStyle(AcornColor.inkTertiary)).textFieldStyle(.plain).font(.acornBody)
                                .autocorrectionDisabled().onSubmit(add)
                                #if os(iOS)
                                .textInputAutocapitalization(.never).keyboardType(.URL)
                                #endif
                                .accessibilityIdentifier("addresses.text")
                        }
                    }
                }
                .padding(24)
            }
            .animation(Motion.standard, value: error)
        }
    }

    private func add() {
        guard !working else { return }
        working = true
        error = nil
        Task {
            do {
                try await store.addAddress(text)
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
            working = false
        }
    }
}
