import SwiftUI

/// What stands between the user and a call with a bot: no key yet, or the
/// server still gets ready. Says what a call is and what it costs, takes the
/// key, shows the progress and starts the call when all is there.
struct CallSetupSheet: View {
    var bot: Bot
    /// Nil: there is nothing to start from here (the first setup), so it only closes.
    var start: (() -> Void)?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var key: Key?
    @State private var waited = false
    private let center = SpeechCenter.shared

    /// The keys a call can use.
    enum Key: String, Identifiable {
        case elevenLabs = "elevenlabs", openRouter = "openrouter"
        var id: String { rawValue }
        var kind: ProviderKind { self == .elevenLabs ? .elevenlabs : .openrouter }
    }

    private var status: VoiceStatus? { center.info?.status }
    private var state: VoiceStatus.State? { status?.state }

    private var confirm: SheetConfirm? {
        switch state {
        case .needsKey: SheetConfirm("Add Key…") { key = .elevenLabs }
        case .ready: start.map { go in SheetConfirm("Start Call") { go() } } ?? SheetConfirm("Done") { dismiss() }
        default: nil
        }
    }

    var body: some View {
        SheetScaffold("Call \(bot.name)", size: CGSize(width: 480, height: 500), cancelTitle: state == .ready && start == nil ? nil : "Not Now", confirm: confirm) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    HStack(spacing: 14) {
                        BlobView(avatar: bot.avatar, breathes: true).frame(width: textScaled(56), height: textScaled(56)).accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 3) {
                            Text("Talk with \(bot.name) as on the phone").font(.acornTitle).foregroundStyle(AcornColor.ink)
                            Text("You speak and \(bot.name) answers out loud. It can do the same things as in the chat.")
                                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        }
                        .fixedSize(horizontal: false, vertical: true)
                    }
                    SettingsGroup {
                        SettingsRow(icon: "waveform", title: "ElevenLabs hears and speaks",
                                    subtitle: "Calls need a key from elevenlabs.io. It stays on your server.")
                        RowDivider()
                        SettingsRow(icon: "creditcard", iconTint: AcornColor.moss, title: "About 30 cents an hour",
                                    subtitle: "ElevenLabs charges your account for the length of the call, also while nobody speaks.")
                    }
                    now
                    if state != nil, state != .needsKey, center.info?.followsTalk == false { FasterCallsHint(quick: center.info?.talkers.contains(where: \.available) == true) { key = .openRouter } }
                }
                .padding(20)
            }
            .background(AcornColor.canvas)
        }
        .animation(Motion.gentle(Motion.standard), value: center.info)
        .sheet(item: $key) { k in
            ProviderKeySheet(id: k.rawValue, kind: k.kind, existing: store.providers.first { $0.id == k.rawValue })
        }
        .task(id: key) {
            // Again after a key sheet closes, and until the server is ready.
            guard key == nil else { return }
            repeat {
                await center.loadInfo(store)
                waited = true
                try? await Task.sleep(for: .seconds(state == .settingUp ? 3 : 10))
            } while !Task.isCancelled && state != .ready
        }
        .accessibilityIdentifier("call.setup")
        #if os(iOS)
        .presentationDetents([.medium, .large])
        #endif
    }

    /// Where it stands.
    @ViewBuilder private var now: some View {
        switch state {
        case .needsKey:
            EmptyView()
        case .ready:
            Label("Everything is ready.", systemImage: "checkmark.circle.fill").font(.acornBody).foregroundStyle(AcornColor.moss)
                .transition(.swap)
        case .settingUp:
            HStack(spacing: 12) {
                ProgressView().controlSize(.small)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Your server gets ready for calls").font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    Text(status?.detail ?? "Just a moment").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    Text("The first time takes a few minutes. You can close this and come back.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
                .fixedSize(horizontal: false, vertical: true)
            }
            .padding(14).frame(maxWidth: .infinity, alignment: .leading).acornSurface()
            .accessibilityElement(children: .combine)
            .transition(.swap)
        case .error, .unavailable:
            ErrorMessageView(AcornError(code: "voice", message: status?.message ?? "Calls do not work on this server.", hint: status?.hint ?? status?.detail)) {
                Task { await center.loadInfo(store) }
            }
        case nil:
            if waited {
                ErrorMessageView(AcornError(code: "voice", message: "Your server does not answer.", hint: "Check the connection.")) { Task { await center.loadInfo(store) } }
            } else {
                ProgressView().controlSize(.small).frame(maxWidth: .infinity)
            }
        }
    }
}

/// What a call lacks without an OpenRouter key.
struct FasterCallsHint: View {
    /// A fast model talks already (with an OpenAI key).
    var quick: Bool
    var add: () -> Void

    var body: some View {
        HintRow(symbol: "bolt", title: quick ? "Talk without the name" : "Quicker answers",
                message: (quick ? "" : "Without an OpenRouter key, each answer takes several seconds. ")
                    + "With one, a bot that listens quietly needs its name only once, not in each line.", action: "Add Key…", tint: AcornColor.amber, run: add)
            .accessibilityIdentifier("call.faster")
    }
}
