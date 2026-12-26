import SwiftUI

/// Settings › Server & Devices › Addresses: the ways to the same server, from
/// home and from elsewhere.
struct ServerAddressGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var adds = false
    @State private var removing: URL?

    var body: some View {
        SettingsGroup(String(localized: "Addresses"), footer: String(localized: "Acorn uses the one that answered last and looks for another one when the network changes. It signs in only where your server has proven who it is.")) {
            ForEach(store.allAddresses, id: \.self) { url in
                SettingsRow(icon: Self.symbol(url), title: Self.breaksAtDots(ServerAddress.display(url)), subtitle: place(url)) {
                    HStack(spacing: Space.s) {
                        if store.allAddresses.count > 1 {
                            Button("Remove…") { removing = url }.buttonStyle(.acornSecondary(small: true))
                                .accessibilityLabel("Remove \(ServerAddress.display(url))")
                                .confirmationDialog("Remove \(removing.map(ServerAddress.display) ?? String(localized: "this address"))?", isPresented: Binding(get: { removing == url }, set: { if !$0, removing == url { removing = nil } }),
                                                    titleVisibility: .visible, presenting: removing) { url in
                                    Button("Remove", role: .destructive) { store.removeAddress(url) }
                                } message: { _ in
                                    Text("This device no longer uses it. You stay signed in, and you can add it again.")
                                }
                        }
                    }
                    .lineLimit(1).fixedSize()
                }
                RowDivider(inset: 52)
            }
            Button("Add Address…") { adds = true }.buttonStyle(.acornSecondary(small: true)).groupRow(vertical: Space.m)
                .accessibilityIdentifier("addresses.add")
        }
        .animation(Motion.standard, value: store.allAddresses)
        .sheet(isPresented: $adds) { AddAddressSheet() }
    }

    /// "In use" stands here and not beside the address: a phone has no room for both.
    private func place(_ url: URL) -> String {
        let place = Self.place(url)
        return url == store.addressInUse && store.streamState == .connected ? place + " · " + String(localized: "In use") : place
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
                      confirm: SheetConfirm(working ? String(localized: "Checking…") : String(localized: "Add"), disabled: working || text.trimmingCharacters(in: .whitespaces).isEmpty, action: add)) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let error { ErrorMessageView(error).transition(.reveal) }
                    SettingsGroup(footer: String(localized: "Another address of the same server, for example one that works away from home. It must answer now: Acorn checks that it is your server before it signs in there.")) {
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
