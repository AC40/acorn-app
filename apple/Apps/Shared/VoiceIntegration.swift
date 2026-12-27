import AcornKit
import AcornUI
import AcornVoice
import SwiftUI

extension View {
    /// Plugs AcornVoice into AcornUI's voice button (`voiceModeView`).
    func acornVoiceMode() -> some View {
        environment(\.voiceModeView) { context in AnyView(VoiceModeHost(context: context)) }
    }
}

/// Voice mode for one bot: AcornVoice's `VoiceModeView` on a LiveKit room.
/// The server opens the room (`POST /api/threads/{id}/voice`); its voice
/// worker hears the user, sends each turn to the bot as a voice message, and
/// speaks the reply, with the providers chosen in Settings › Voice.
struct VoiceModeHost: View {
    let context: VoiceModeContext
    @State private var session: VoiceSession

    init(context: VoiceModeContext) {
        self.context = context
        let connection = VoiceConnection.acorn(api: context.store.api, thread: context.bot.threadId)
        #if os(iOS)
        // The system would take the microphone from a talk that is being recorded.
        // Hidden content stays hidden: the Lock Screen shows the name of a call.
        let name = IntentApp.model?.system?.lock.hidesOutside == true ? "Acorn" : context.bot.name
        _session = State(initialValue: VoiceSession(connection: connection, name: name, phone: .system,
                                                    wantsPhone: { PhoneCalls.isOn() && IntentApp.model?.recordings.isRecording != true }))
        #else
        _session = State(initialValue: VoiceSession(connection: connection))
        #endif
    }

    var body: some View {
        VoiceModeView(session: session, botName: context.bot.name,
                      colors: context.bot.avatar.paletteColors, seed: context.bot.avatar.seed, shape: context.bot.avatar.shape, own: context.bot.avatar.own) {
            context.dismiss()
        }
        // Between the name and the controls: what waits for a decision.
        .overlay {
            CallApprovals(store: context.store, bot: context.bot)
                .padding(.top, 104).padding(.bottom, 148).padding(.horizontal, 16)
        }
        .onAppear { SpeechCenter.shared.quiet() }
    }
}

extension VoiceConnection {
    /// Voice mode through the Acorn server.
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
