import SwiftUI

struct CallSetupSheet: View {
    var bot: Bot
    var start: (() -> Void)?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var key: Need?
    @State private var waited = false
    private let center = SpeechCenter.shared

    struct Need: Identifiable, Equatable {
        var id: String
        var kind: ProviderKind
        static let openRouter = Need(id: "openrouter", kind: .openrouter)
        static func speech(_ provider: String) -> Need {
            Need(id: provider, kind: provider == VoiceProvider.ownServer ? .voiceServer : provider == VoiceProvider.openAI ? .openai : .elevenlabs)
        }
    }

    private var makers: [String] {
        let s = center.info?.settings
        let hears = s?.hears ?? VoiceProvider.elevenLabs, speaks = s?.speaks ?? VoiceProvider.elevenLabs
        return hears == speaks ? [hears] : [hears, speaks]
    }
    private var needed: Need { .speech(center.info?.missingProvider ?? makers[0]) }

    private var status: VoiceStatus? { center.info?.status }
    private var state: VoiceStatus.State? { status?.state }

    private var confirm: SheetConfirm? {
        switch state {
        case .needsKey: SheetConfirm(needed.kind == .voiceServer ? String(localized: "Add Server…") : String(localized: "Add Key…")) { key = needed }
        case .ready: start.map { go in SheetConfirm(String(localized: "Start Call")) { go() } } ?? SheetConfirm(String(localized: "Done")) { dismiss() }
        default: nil
        }
    }

    var body: some View {
        SheetScaffold(String(localized: "Call \(bot.name)"), size: CGSize(width: 480, height: 500), cancelTitle: state == .ready && start == nil ? nil : String(localized: "Not Now"), confirm: confirm) {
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
                        if makers == [VoiceProvider.elevenLabs] {
                            SettingsRow(icon: "waveform", title: String(localized: "ElevenLabs hears and speaks"),
                                        subtitle: String(localized: "Calls need a key from elevenlabs.io. It stays on your server."))
                            RowDivider()
                            SettingsRow(icon: "creditcard", iconTint: AcornColor.moss, title: String(localized: "About 30 cents an hour"),
                                        subtitle: String(localized: "ElevenLabs charges your account for the length of the call, also while nobody speaks."))
                        } else {
                            SettingsRow(icon: "waveform", title: makers.count == 1 ? String(localized: "\(name(makers[0]).capitalizedFirst) hears and speaks") : String(localized: "\(name(makers[0]).capitalizedFirst) hears, \(name(makers[1])) speaks"),
                                        subtitle: String(localized: "Change this in Settings › Voice."))
                            if let paid = makers.first(where: { $0 != VoiceProvider.ownServer }) {
                                RowDivider()
                                SettingsRow(icon: "creditcard", iconTint: AcornColor.moss, title: String(localized: "Calls cost money"),
                                            subtitle: String(localized: "\(name(paid)) charges your account for them."))
                            }
                        }
                    }
                    now
                    if state != nil, state != .needsKey, center.info?.followsTalk == false { FasterCallsHint(quick: center.info?.talkers.contains(where: \.available) == true) { key = .openRouter } }
                }
                .padding(20)
            }
        }
        .animation(Motion.standard, value: center.info)
        .sheet(item: $key) { k in
            ProviderKeySheet(id: k.id, kind: k.kind, existing: store.providers.first { $0.id == k.id })
                .environment(\.isPartSheet, false)
        }
        .task(id: key) {
            guard key == nil else { return }
            repeat {
                await center.loadInfo(store)
                waited = true
                try? await Task.sleep(for: .seconds(state == .settingUp ? 3 : 10))
            } while !Task.isCancelled && state != .ready
        }
        .accessibilityIdentifier("call.setup")
        #if os(iOS)
        .acornPartSheet()
        #endif
    }

    private func name(_ provider: String) -> String { VoiceProvider.inSentence(provider) }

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
                    Text(status?.detail ?? String(localized: "Just a moment")).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    Text("The first time takes a few minutes. You can close this and come back.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
                .fixedSize(horizontal: false, vertical: true)
            }
            .padding(14).frame(maxWidth: .infinity, alignment: .leading).acornSurface()
            .accessibilityElement(children: .combine)
            .transition(.swap)
        case .error, .unavailable:
            ErrorMessageView(AcornError(code: "voice", message: status?.message ?? String(localized: "Calls do not work on this server."), hint: status?.hint ?? status?.detail)) {
                Task { await center.loadInfo(store) }
            }
        case nil:
            if waited {
                ErrorMessageView(AcornError(code: "voice", message: String(localized: "Your server does not answer."), hint: String(localized: "Check the connection."))) { Task { await center.loadInfo(store) } }
            } else {
                ProgressView().controlSize(.small).frame(maxWidth: .infinity)
            }
        }
    }
}

struct FasterCallsHint: View {
    var quick: Bool
    var add: () -> Void

    var body: some View {
        HintRow(symbol: "bolt", title: quick ? String(localized: "Continuous conversation") : String(localized: "Quicker answers"),
                message: (quick ? "" : String(localized: "Without an OpenRouter key, each answer takes several seconds.") + " ")
                    + String(localized: "With one, a bot that listens quietly needs its name only once, not in each line."), action: String(localized: "Add Key…"), tint: AcornColor.amber, run: add)
            .accessibilityIdentifier("call.faster")
    }
}
