import AcornKit
import SwiftUI

/// "Acorn 0.4.2 is there": at the bottom of the Mac's sidebar and on top of the bots on the iPhone.
struct UpdateNoticeButton: View {
    var notice = UpdateNotice.shared
    @State private var open = false

    var body: some View {
        // A container that is always there: it opens and closes the room for the button.
        VStack(spacing: 0) {
            if let stage = notice.stage {
                row(stage)
                    #if os(macOS)
                    .padding(.horizontal, 10).padding(.top, 4)
                    #endif
                    .transition(.reveal)
            }
        }
        .animation(Motion.standard, value: notice.stage.map(Self.kind))
    }

    /// The words may change without a movement of the whole button.
    private static func kind(_ stage: UpdateNotice.Stage) -> String { words(stage).symbol }

    static func words(_ stage: UpdateNotice.Stage) -> (symbol: String, title: String, tint: Color) {
        switch stage {
        case .offer(let offer): ("arrow.down.circle.fill", String(localized: "Acorn \(offer.version) is there"), AcornColor.accent)
        case .waiting: ("clock.fill", String(localized: "Update waits for the bots"), AcornColor.accent)
        case .server(_, _, let away): ("", away ? String(localized: "The server starts again…") : String(localized: "Updating the server…"), AcornColor.accent)
        case .restarting(let count): ("arrow.clockwise.circle.fill", String(localized: "New start in \(count) s"), AcornColor.accent)
        case .mac: ("", String(localized: "Updating this Mac…"), AcornColor.accent)
        case .macWaits: ("clock.fill", String(localized: "Update waits for you"), AcornColor.accent)
        case .failed: ("exclamationmark.triangle.fill", String(localized: "Update failed"), AcornColor.rust)
        }
    }

    private func row(_ stage: UpdateNotice.Stage) -> some View {
        let words = Self.words(stage)
        return HStack(spacing: 0) {
            Button { open = true } label: {
                HStack(spacing: Space.s) {
                    if words.symbol.isEmpty { SpinnerRing(color: words.tint, size: textScaled(13)) } else {
                        Image(systemName: words.symbol).foregroundStyle(words.tint)
                    }
                    Text(words.title).foregroundStyle(AcornColor.ink).lineLimit(1).monospacedDigit()
                    Spacer(minLength: 0)
                }
                .font(.acornCallout.weight(.medium))
                .padding(.leading, 10).padding(.vertical, Self.height)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint("Shows what is updated")
            .accessibilityIdentifier("update.notice")
            if canDismiss(stage) {
                Button { Task { await notice.dismiss() } } label: { Image(systemName: "xmark").font(.system(size: 10, weight: .semibold)) }
                    .buttonStyle(.acornIcon(size: Self.closeSize))
                    .help("Hide until the next version")
                    .accessibilityLabel("Hide until the next version")
                    .accessibilityIdentifier("update.dismiss")
                    .padding(.trailing, 4)
            }
        }
        .acornSurface(words.tint.opacity(0.10), radius: Radius.s, stroke: words.tint.opacity(0.28))
        #if os(macOS)
        .popover(isPresented: $open, arrowEdge: .trailing) { UpdateDetails(notice: notice) { open = false }.frame(width: textScaled(340)) }
        #else
        .sheet(isPresented: $open) {
            SheetScaffold(String(localized: "Update"), cancelTitle: nil, confirm: SheetConfirm(String(localized: "Done")) { open = false }) {
                ScrollView { UpdateDetails(notice: notice) { open = false } }
            }
            .acornPartSheet()
        }
        #endif
    }

    #if os(macOS)
    private static let height: CGFloat = 7, closeSize: CGFloat = 20
    #else
    private static let height: CGFloat = 12, closeSize: CGFloat = 44
    #endif

    private func canDismiss(_ stage: UpdateNotice.Stage) -> Bool {
        switch stage {
        case .offer, .failed: true
        default: false
        }
    }
}

/// What is updated, in which order, and what it interrupts.
struct UpdateDetails: View {
    var notice: UpdateNotice
    var close: () -> Void
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: Space.l) {
            switch notice.stage {
            case .offer(let offer): self.offer(offer)
            case .waiting(let busy):
                title(String(localized: "Waiting for bots to finish"))
                note(busy.isEmpty ? String(localized: "Starting shortly.") : String(localized: "Working now: \(ServerUpdateGroup.list(busy))"))
                Button("Cancel") { Task { await notice.cancel() } }.buttonStyle(.acornSecondary(small: true))
            case .server(let to, let step, let away):
                title(String(localized: "Installing Acorn \(to)"))
                note(away ? String(localized: "Restarting server. Acorn will reconnect automatically.") : step.map { "\($0)…" } ?? String(localized: "Starting…"))
            case .restarting(let count):
                title(String(localized: "The server is updated"))
                note(String(localized: "Acorn on this Mac starts again in \(count) seconds.")).monospacedDigit()
                Button("Later") { notice.later() }.buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("update.later")
            case .mac:
                title(String(localized: "Updating this Mac"))
                note(String(localized: "Acorn starts again by itself."))
            case .macWaits:
                title(String(localized: "Update waits for you"))
                note(AppUpdate.waitingText)
            case .failed(let why):
                title(String(localized: "Update failed"))
                note(why)
                HStack(spacing: Space.s) {
                    if notice.offer?.canStart == true {
                        Button("Try Again") { start(whenIdle: false) }.buttonStyle(.acornPrimary(small: true))
                    }
                    Button("Dismiss") { Task { await notice.dismiss() } }.buttonStyle(.acornSecondary(small: true))
                }
            case nil:
                title(String(localized: "This is the newest version."))
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Space.l)
        // What works may have changed since the notice came.
        .task { await notice.read() }
        .accessibilityIdentifier("update.details")
    }

    private func title(_ text: String) -> some View {
        Text(text).font(.acornHeadline).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true).accessibilityAddTraits(.isHeader)
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
    }

    @ViewBuilder private func offer(_ offer: UpdateOffer) -> some View {
        let busy = offer.server.map { $0.can ? $0.busy : [] } ?? []
        VStack(alignment: .leading, spacing: 4) {
            title(String(localized: "Acorn \(offer.version) is there"))
            Link("What's New", destination: AcornRelease.notes(of: offer.version)).font(.acornCallout).tint(AcornColor.accent)
        }
        VStack(alignment: .leading, spacing: Space.m) {
            if let server = offer.server {
                part("server.rack", store.account.serverName, change(server.from, offer.version)) {
                    if server.can { note(String(localized: "It is away for a minute or two and makes a backup first.")) } else {
                        // The server says it, in English.
                        if let reason = server.reason { note(reason) }
                        if let command = server.command { CommandToCopy(command) }
                    }
                }
            }
            if let mac = offer.mac {
                part("laptopcomputer", String(localized: "This Mac"), change(mac, offer.version)) { note(String(localized: "Acorn starts again by itself.")) }
                #if os(macOS)
                if let phone = PhoneSetup.shared.installed, phone.keepsFresh {
                    part("iphone", phone.phone.name, nil) { note(String(localized: "Follows by itself when it is near this Mac.")) }
                }
                #endif
            }
            if let phone = offer.phone {
                part("iphone", String(localized: "This iPhone"), change(phone, offer.version)) {
                    note(String(localized: "Update from your Mac. Open Acorn there while both devices are on the same Wi-Fi: Settings › Devices › Acorn for iPhone."))
                }
            }
        }
        if !busy.isEmpty {
            note(String(localized: "Active now: \(ServerUpdateGroup.list(busy)). Updating interrupts running work and ends active calls; bots resume afterward."))
        }
        if offer.canStart {
            HStack(spacing: Space.s) {
                if !busy.isEmpty {
                    Button("Update When Idle") { start(whenIdle: true) }.buttonStyle(.acornPrimary(small: true)).accessibilityIdentifier("update.whenIdle")
                    Button("Update Now") { start(whenIdle: false) }.buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("update.now")
                } else {
                    // A server that needs its command is not part of it.
                    Button(offer.server.map { !$0.can } == true ? "Update This Mac" : "Update Now") { start(whenIdle: false) }.buttonStyle(.acornPrimary(small: true)).accessibilityIdentifier("update.now")
                }
            }
            .disabled(notice.isAsking)
        }
        if let status = notice.status, status.canAuto, !status.auto {
            Divider()
            Button("Update the Server Automatically at Night") { Task { await notice.setAuto(true) } }
                .buttonStyle(.acornLink(.acornCallout)).accessibilityIdentifier("update.auto")
        }
    }

    private func change(_ from: String, _ to: String) -> String { "\(from) → \(to)" } // stays English

    private func part(_ symbol: String, _ name: String, _ change: String?, @ViewBuilder _ more: () -> some View) -> some View {
        HStack(alignment: .top, spacing: Space.m) {
            SymbolTile(symbol, tint: AcornColor.accent)
            VStack(alignment: .leading, spacing: 3) {
                Text(name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                if let change { Text(change).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).monospacedDigit() }
                more()
            }
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .contain)
    }

    private func start(whenIdle: Bool) { Task { await notice.update(whenIdle: whenIdle) } }
}

/// At the end of the first setup. Off until the user says yes: the server then
/// installs new code without anybody looking.
struct AutoUpdateQuestion: View {
    @Environment(AcornStore.self) private var store
    @State private var status: ServerUpdate?
    @State private var error: AcornError?
    private let isGiven: Bool

    init(status: ServerUpdate? = nil) {
        _status = State(initialValue: status)
        isGiven = status != nil
    }

    var body: some View {
        VStack(spacing: 0) {
            if let status, status.canAuto, !status.auto {
                VStack(alignment: .leading, spacing: 10) {
                    Text("Keep your server up to date?").font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                    Text("We recommend it. New versions are installed at night, a day after they come out, when no bot works. The server makes a backup first. You can change this in Settings.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    if let error { ErrorMessageView(error) }
                    HStack(spacing: 10) {
                        Button("Yes, at Night") {
                            Task { do { self.status = try await store.api.setServerAutoUpdate(true) } catch { self.error = AcornError.from(error) } }
                        }
                        .accessibilityIdentifier("autoUpdate.yes")
                        Button("No, I'll Do It") { self.status = nil }.accessibilityIdentifier("autoUpdate.no")
                    }
                    .buttonStyle(.acornSecondary(small: true))
                }
                .padding(14)
                .frame(maxWidth: 420, alignment: .leading)
                .acornSurface()
                .transition(.opacity)
            } else {
                // One question at a time.
                NumbersQuestion()
            }
        }
        .animation(Motion.standard, value: status)
        .task { if !isGiven { status = try? await store.api.serverUpdate() } }
    }
}
