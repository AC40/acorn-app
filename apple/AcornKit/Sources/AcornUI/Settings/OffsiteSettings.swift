import SwiftUI

/// Settings › Backup & Storage › Copy to another place: where the copies of
/// the backups go, and how that works.
struct OffsiteGroup: View {
    var status: OffsiteStatus
    var overview: BackupOverview
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?
    @State private var edits = false
    @State private var lists = false
    @State private var asksForKey = false

    static let note = String(localized: "Copies are locked with your password before they leave the server, so nobody at the other place can read them. Acorn reads each copy back and compares it.")

    var body: some View {
        SettingsGroup(String(localized: "Copy to another place"), footer: status.isSetUp ? Self.note : String(localized: "Backups lie on the same disk as the server. A copy in another place is still there if the disk breaks.") + " " + Self.note) {
            if status.isSetUp { ready } else { empty }
            if let error { RowDivider(); ErrorMessageView(error).groupRow(vertical: Space.m) }
        }
        .animation(Motion.standard, value: status)
        .sheet(isPresented: $edits) { OffsiteSetupSheet(status: status) }
        .sheet(isPresented: $lists) { OffsiteCopiesSheet() }
    }

    private var empty: some View {
        SettingsRow(icon: "externaldrive.connected.to.line.below", title: String(localized: "No other place yet"), subtitle: String(localized: "Another computer over SFTP, or storage like Amazon S3, Backblaze B2 or MinIO.")) {
            Button("Set Up…") { edits = true }.buttonStyle(.acornSecondary(small: true)).keepsOneLine().accessibilityIdentifier("offsite.setup")
        }
    }

    @ViewBuilder private var ready: some View {
        SettingsRow(icon: symbol, iconTint: tint, title: title, subtitle: detail) {
            Button(status.needsAttention ? "Try Again" : "Copy Now") { run { try await store.api.copyOffsite() } }
                .buttonStyle(.acornSecondary(small: true))
                .disabled(overview.job != nil || !status.on)
                .accessibilityIdentifier("offsite.copy")
        }
        if status.code == "host_key_changed" {
            RowDivider()
            SettingsRow(title: String(localized: "The other server shows a new key"), subtitle: String(localized: "Known until now: \(status.hostKey ?? "")")) {
                Button("Trust It…") { asksForKey = true }.buttonStyle(.acornSecondary(small: true))
                    .confirmationDialog("Trust the new key of \(status.host)?", isPresented: $asksForKey, titleVisibility: .visible) {
                        Button("Trust It and Try Again") {
                            run {
                                store.setBackups(try await store.api.saveOffsite(OffsitePatch(forgetHostKey: true)))
                                return try await store.api.copyOffsite()
                            }
                        }
                    } message: {
                        Text("The server there shows another key than before. That is normal after it was set up again. If it was not, somebody may be in between: do not trust it.")
                    }
            }
        }
        if status.on, overview.settings.every == .off {
            RowDivider()
            SettingsRow(title: String(localized: "Automatic backups are off"), subtitle: String(localized: "Only automatic backups are copied by themselves.")) {
                Button("Back Up Daily") {
                    var next = overview.settings
                    next.every = .daily
                    run { try await store.api.saveBackupSettings(next) }
                }
                .buttonStyle(.acornSecondary(small: true))
            }
        }
        RowDivider()
        SettingsRow(title: String(localized: "Copy automatic backups")) {
            Toggle("Copy automatic backups", isOn: Binding(get: { status.on }, set: { v in run { try await store.api.saveOffsite(OffsitePatch(on: v)) } }))
                .labelsHidden().tint(AcornColor.moss)
                .accessibilityIdentifier("offsite.on")
        }
        RowDivider()
        SettingsRow(title: String(localized: "Place"), subtitle: status.place + (status.folder.isEmpty ? "" : " · \(status.folder)")) {
            Button("Change…") { edits = true }.buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("offsite.change")
        }
        RowDivider()
        SettingsRow(title: String(localized: "Keep"), subtitle: String(localized: "Older copies that this server made are deleted there. Other files stay.")) {
            PopUpPicker(String(localized: "Keep"), selection: Binding(get: { status.keep }, set: { v in run { try await store.api.saveOffsite(OffsitePatch(keep: v)) } })) {
                ForEach(Set([3, 7, 14, 30, 60, 90, 180, 365, status.keep]).sorted(), id: \.self) { Text(BackupSettingsView.count($0)).tag($0) }
            }
        }
        RowDivider()
        SettingsRow(title: String(localized: "Restore from there"), subtitle: fetched) {
            Button("Show Copies…") { lists = true }.buttonStyle(.acornSecondary(small: true))
                .disabled(overview.job != nil)
                .accessibilityIdentifier("offsite.list")
        }
    }

    private var symbol: String {
        switch status.state {
        case .failed, .late: "externaldrive.badge.xmark"
        case .ok: "externaldrive.badge.checkmark"
        case .off, .waiting: "externaldrive.connected.to.line.below"
        }
    }

    private var tint: Color {
        switch status.state {
        case .failed, .late: AcornColor.rust
        case .ok: AcornColor.moss
        case .off: AcornColor.inkTertiary
        case .waiting: AcornColor.accent
        }
    }

    private var title: String {
        let last = status.lastOkAt.map { $0.timeIntervalSinceNow > -60 ? String(localized: "Last copy just now") : String(localized: "Last copy \($0.formatted(.relative(presentation: .named)))") }
        return switch status.state {
        case .failed: String(localized: "The last copy did not work")
        case .late: String(localized: "No copy for days")
        case .off: String(localized: "Off")
        case .waiting: String(localized: "No copy yet")
        case .ok: last ?? String(localized: "Copied")
        }
    }

    private var detail: String {
        switch status.state {
        case .failed, .late:
            var parts = [status.message, status.hint].compactMap(\.self)
            if status.on, status.state == .failed { parts.append(String(localized: "Acorn tries again every hour.")) }
            if let at = status.lastOkAt { parts.append(String(localized: "Last copy that worked: \(at.formatted(date: .abbreviated, time: .shortened)).")) }
            return parts.joined(separator: " ")
        case .off: return String(localized: "Nothing is copied by itself.")
        case .waiting: return String(localized: "The next automatic backup is copied.")
        case .ok: return status.message ?? status.lastOkAt.map { $0.formatted(date: .abbreviated, time: .shortened) } ?? ""
        }
    }

    private var fetched: String {
        guard let f = status.fetched, f.at > .now.addingTimeInterval(-86_400) else { return String(localized: "Get a copy back to this server. Nothing changes until you restore it.") }
        return f.message
    }

    private func run(_ work: @escaping () async throws -> BackupOverview) {
        error = nil
        Task {
            do { store.setBackups(try await work()) } catch { self.error = AcornError.from(error) }
        }
    }
}

/// Asks where the copies go, tries it, and turns them on.
struct OffsiteSetupSheet: View {
    var status: OffsiteStatus
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var kind = OffsiteStatus.Kind.sftp
    @State private var host = ""
    @State private var port = "22"
    @State private var user = ""
    @State private var signIn = OffsiteStatus.SignIn.password
    @State private var login = ""
    @State private var folder = ""
    @State private var endpoint = ""
    @State private var region = ""
    @State private var bucket = ""
    @State private var accessKey = ""
    @State private var password = ""
    @State private var again = ""
    @State private var changesPassword = false
    @State private var working = false
    @State private var works = false
    @State private var error: AcornError?

    /// As it is now on the server: the key and the fingerprint come with the steps.
    private var now: OffsiteStatus { store.backups?.offsite ?? status }
    private var asksPassword: Bool { !now.hasPassword || changesPassword }
    /// A saved sign-in stays with the place it was typed in for.
    private var samePlace: Bool {
        now.kind == kind && now.host == trim(host) && now.port == Int(port) && now.user == trim(user) && now.accessKey == trim(accessKey) && endpointIsSame
    }
    private var endpointIsSame: Bool {
        let e = trim(endpoint)
        return now.endpoint == e || now.endpoint == "https://" + e
    }
    private var hasLogin: Bool { !login.isEmpty || (now.hasLogin && samePlace) }

    private var ready: Bool {
        guard !working, !asksPassword || (password.count >= 8 && password == again) else { return false }
        return switch kind {
        case .sftp: hasServer && (signIn == .key ? now.publicKey != nil : hasLogin)
        case .s3: !trim(endpoint).isEmpty && !trim(bucket).isEmpty && !trim(accessKey).isEmpty && hasLogin
        }
    }
    private var hasServer: Bool { !trim(host).isEmpty && !trim(user).isEmpty && Int(port) != nil }

    var body: some View {
        SheetScaffold(String(localized: "Copy to Another Place"), size: CGSize(width: 540, height: 620), cancelTitle: works ? nil : String(localized: "Cancel"),
                      confirm: works ? SheetConfirm(String(localized: "Done")) { dismiss() } : SheetConfirm(working ? String(localized: "Testing…") : String(localized: "Test & Turn On"), disabled: !ready, action: save)) {
            if works { done } else { form }
        }
        .interactiveDismissDisabled(working)
        .onAppear(perform: fill)
    }

    private var form: some View {
        Form {
            Section {
                SegmentedChoice(String(localized: "Kind"), selection: $kind, options: OffsiteStatus.Kind.allCases, showsTitle: true) { $0 == .sftp ? "SFTP" : "S3 storage" }
            } footer: {
                Text(kind == .sftp ? "Any computer you reach over SSH: a NAS, another server, a storage box." : "Amazon S3 and storage that works like it, such as Backblaze B2, Cloudflare R2 or MinIO.")
                    .fixedSize(horizontal: false, vertical: true)
            }
            if kind == .sftp { sftp } else { s3 }
            lock
            if let error { Section { ErrorMessageView(error) } }
        }
        .formStyle(.grouped)
        .disabled(working)
    }

    @ViewBuilder private var sftp: some View {
        Section("Server") {
            TextField("Server", text: $host, prompt: Text("nas.local")).codeEntry().accessibilityIdentifier("offsite.host")
            TextField("Port", text: $port, prompt: Text("22")).codeEntry()
            TextField("User", text: $user, prompt: Text("backup")).codeEntry().accessibilityIdentifier("offsite.user")
            TextField("Folder", text: $folder, prompt: Text("acorn-backups")).codeEntry()
        }
        Section {
            SegmentedChoice(String(localized: "Sign in with"), selection: $signIn, options: OffsiteStatus.SignIn.allCases, showsTitle: true) { $0 == .password ? String(localized: "A password") : String(localized: "A key") }
            if signIn == .password {
                SecureField("Password of the user", text: $login, prompt: Text(now.hasLogin && samePlace ? "Saved" : "Password")).accessibilityIdentifier("offsite.login")
            } else if let line = now.publicKey {
                Text(line).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                    .accessibilityLabel("Public key of this server")
                Button("Copy Key") { Clipboard.copy(line); Haptics.success() }.buttonStyle(.acornSecondary(small: true))
            } else {
                Button("Make a Key") { makeKey() }.buttonStyle(.acornSecondary(small: true)).disabled(!hasServer || working).accessibilityIdentifier("offsite.key")
            }
        } footer: {
            Text(signIn == .password ? "It is kept in the vault of this server and never shown again."
                 : now.publicKey == nil ? "Acorn makes a key for this server. Its secret half never leaves the server." : "Add this line to ~/.ssh/authorized_keys of the user on the other server. Then press Test & Turn On.")
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var s3: some View {
        Section {
            TextField("Address", text: $endpoint, prompt: Text("https://s3.eu-central-1.amazonaws.com")).codeEntry().accessibilityIdentifier("offsite.endpoint")
            TextField("Region", text: $region, prompt: Text("us-east-1")).codeEntry()
            TextField("Bucket", text: $bucket, prompt: Text("my-backups")).codeEntry().accessibilityIdentifier("offsite.bucket")
            TextField("Folder", text: $folder, prompt: Text("acorn-backups")).codeEntry()
            TextField("Access key", text: $accessKey, prompt: Text("Key ID")).codeEntry()
            SecureField("Secret key", text: $login, prompt: Text(now.hasLogin && samePlace ? "Saved" : "Secret key"))
        } header: { Text("Storage") } footer: {
            Text("The key needs to read, write, list and delete in this bucket. Use one that can do nothing else. Your storage provider may charge for space and traffic.")
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var lock: some View {
        Section {
            if asksPassword {
                SecureField("Password", text: $password).textContentType(.newPassword).accessibilityIdentifier("offsite.password")
                SecureField("Again", text: $again).textContentType(.newPassword).accessibilityIdentifier("offsite.password.again")
            } else {
                LabeledContent("Password") {
                    Button("Change…") { withAnimation(Motion.standard) { changesPassword = true } }.buttonStyle(.acornSecondary(small: true))
                }
            }
        } header: { Text("Lock the copies") } footer: {
            Text(note).foregroundStyle(hint.isEmpty ? AcornColor.inkSecondary : AcornColor.rust).fixedSize(horizontal: false, vertical: true)
        }
    }

    private var hint: String {
        guard asksPassword else { return "" }
        if !password.isEmpty, password.count < 8 { return String(localized: "Use at least 8 characters.") }
        if !again.isEmpty, again != password { return String(localized: "The two passwords are not the same.") }
        return ""
    }

    private var note: String {
        if !hint.isEmpty { return hint }
        if !asksPassword { return String(localized: "Older copies keep the password they were made with.") }
        return String(localized: "Write it down outside of this server. If the server is gone, you need it to open the copies, and nobody can find it again. To restore copies of an earlier server, enter the password you used there.")
    }

    private var done: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Label("It works", systemImage: "checkmark.circle.fill").font(.acornHeadline).foregroundStyle(AcornColor.moss)
                Text("Acorn signed in, wrote a small file, read it back and removed it. From now on, each automatic backup is copied to \(now.place).")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                if now.kind == .sftp, let key = now.hostKey {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Key of the other server").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                        Text(key).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                        Text("Acorn remembers this key and stops if the server shows another one. To be sure, compare it with what ssh-keygen -lf prints there.")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(Space.m).frame(maxWidth: .infinity, alignment: .leading).acornGroup()
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func trim(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func fill() {
        kind = status.kind
        host = status.host
        port = String(status.port == 0 ? 22 : status.port)
        user = status.user
        signIn = status.signIn
        folder = status.folder
        endpoint = status.endpoint
        region = status.region
        bucket = status.bucket
        accessKey = status.accessKey
    }

    private var patch: OffsitePatch {
        var p = OffsitePatch()
        p.kind = kind
        p.folder = trim(folder)
        if kind == .sftp {
            p.host = trim(host)
            p.port = Int(port)
            p.user = trim(user)
            p.signIn = signIn
        } else {
            p.endpoint = trim(endpoint)
            p.region = trim(region)
            p.bucket = trim(bucket)
            p.accessKey = trim(accessKey)
        }
        if !login.isEmpty, kind == .s3 || signIn == .password { p.login = login }
        if asksPassword, !password.isEmpty { p.password = password }
        return p
    }

    private func makeKey() {
        var p = patch
        p.password = nil // typed in, perhaps not to the end
        work { store.setBackups(try await store.api.saveOffsite(p)) }
    }

    private func save() {
        guard ready else { return }
        work {
            store.setBackups(try await store.api.saveOffsite(patch))
            store.setBackups(try await store.api.testOffsite())
            store.setBackups(try await store.api.saveOffsite(OffsitePatch(on: true)))
            Haptics.success()
            withAnimation(Motion.page) { works = true }
        }
    }

    private func work(_ steps: @escaping () async throws -> Void) {
        working = true
        error = nil
        Task {
            do { try await steps() } catch { self.error = AcornError.from(error) }
            working = false
        }
    }
}

/// The files in the other place, to get one back.
struct OffsiteCopiesSheet: View {
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var copies: [OffsiteCopy]?
    @State private var error: AcornError?

    init(copies: [OffsiteCopy]? = nil) { _copies = State(initialValue: copies) }

    var body: some View {
        SheetScaffold(String(localized: "Copies in the Other Place"), size: CGSize(width: 520, height: 520), cancelTitle: String(localized: "Close")) {
            ScrollView {
                VStack(alignment: .leading, spacing: Space.l) {
                    if let error { ErrorMessageView(error) { Task { await load() } } }
                    if let copies {
                        if copies.isEmpty {
                            EmptyStateView(symbol: "externaldrive", title: String(localized: "No copies there"), message: String(localized: "The next automatic backup is copied. You can also press Copy Now."))
                        } else {
                            SettingsGroup(footer: String(localized: "Get brings the copy to the list of backups on this server. There you choose Restore.")) {
                                ForEach(Array(copies.enumerated()), id: \.element.id) { i, c in
                                    if i > 0 { RowDivider() }
                                    row(c)
                                }
                            }
                        }
                    } else if error == nil {
                        SkeletonRows(count: 4, avatar: false)
                    }
                }
                .padding(24)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .task { if copies == nil { await load() } }
    }

    private func row(_ c: OffsiteCopy) -> some View {
        SettingsRow(title: c.createdAt.formatted(date: .abbreviated, time: .shortened),
                    subtitle: BackupSettingsView.size(c.size) + (c.own ? "" : " · " + String(localized: "made by another server"))) {
            Button("Get") { get(c) }.buttonStyle(.acornSecondary(small: true))
                .accessibilityLabel("Get the copy of \(c.createdAt.formatted(date: .abbreviated, time: .shortened))")
        }
    }

    private func load() async {
        error = nil
        do { copies = try await store.api.offsiteCopies() } catch { self.error = AcornError.from(error) }
    }

    private func get(_ c: OffsiteCopy) {
        Task {
            do {
                store.setBackups(try await store.api.fetchOffsite(c.name))
                dismiss()
            } catch { self.error = AcornError.from(error) }
        }
    }
}

private extension View {
    /// Names, addresses and keys: nothing corrects them.
    func codeEntry() -> some View {
        autocorrectionDisabled()
            #if os(iOS)
            .textInputAutocapitalization(.never)
            #endif
    }
}
