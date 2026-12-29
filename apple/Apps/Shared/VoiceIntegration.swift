import AcornKit
import AcornUI
import AcornVoice
import SwiftUI

extension View {
    func acornVoiceMode() -> some View {
        environment(\.voiceModeView) { context in AnyView(VoiceModeHost(context: context)) }
    }
}

struct VoiceModeHost: View {
    let context: VoiceModeContext
    @State private var session: VoiceSession

    init(context: VoiceModeContext) {
        self.context = context
        let connection = VoiceConnection.acorn(api: context.store.api, thread: context.bot.threadId)
        #if os(iOS)
        _session = State(initialValue: VoiceSession(connection: connection, name: Self.nameOnLockScreen(for: context.bot), phone: .system,
                                                    wantsPhone: { PhoneCalls.isOn() && !Self.recordingNeedsTheMicrophone }))
        #else
        _session = State(initialValue: VoiceSession(connection: connection))
        #endif
    }

    #if os(iOS)
    private static func nameOnLockScreen(for bot: Bot) -> String {
        IntentApp.model?.system?.lock.hidesOutside == true ? "Acorn" : bot.name
    }

    private static var recordingNeedsTheMicrophone: Bool { IntentApp.model?.recordings.isRecording == true }
    #endif

    var body: some View {
        VoiceModeView(session: session, botName: context.bot.name,
                      colors: context.bot.avatar.paletteColors, seed: context.bot.avatar.seed, shape: context.bot.avatar.shape, own: context.bot.avatar.own) {
            context.dismiss()
        }
        .overlay {
            CallApprovals(store: context.store, bot: context.bot)
                .padding(.top, 104).padding(.bottom, 148).padding(.horizontal, 16)
        }
        .onAppear {
            context.attach(session)
            SpeechCenter.shared.quiet()
        }
    }
}

extension VoiceSession: LiveVoice {
    public var hasStopped: Bool { error != nil }
}

extension VoiceConnection {
    static func acorn(api: APIClient, thread: String) -> VoiceConnection {
        VoiceConnection(
            join: {
                do {
                    let join = try await api.startVoice(thread: thread)
                    return Join(url: join.url, token: join.token)
                } catch let error as AcornError {
                    throw VoiceError.server(message: error.message, hint: error.hint)
                }
            },
            transcribe: { url in
                let data = try Data(contentsOf: url)
                do {
                    return try await api.transcribe(fileName: url.lastPathComponent, data: data)
                } catch let error as AcornError {
                    throw VoiceError.server(message: error.message, hint: error.hint)
                }
            })
    }
}
