import AcornBlob
import AcornKit
import SwiftUI

struct FoldedContent<Content: View>: View {
    @ViewBuilder var content: Content
    @State private var height: CGFloat = 0
    @State private var open = false

    private let limit: CGFloat = 260
    private var isLong: Bool { height > limit + 60 }

    private var measured: some View {
        content
            .fixedSize(horizontal: false, vertical: true)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
    }

    var body: some View {
        let cut = isLong && !open
        VStack(alignment: .leading, spacing: Space.s) {
            if isLong {
                measured
                    .frame(height: cut ? limit : nil, alignment: .top)
                    .clipped()
                    .mask {
                        VStack(spacing: 0) {
                            Color.black
                            LinearGradient(colors: [.black, .black.opacity(cut ? 0 : 1)], startPoint: .top, endPoint: .bottom).frame(height: cut ? 56 : 0)
                        }
                    }
            } else {
                measured
            }
            if isLong {
                Button(open ? "Show Less" : "Show All") { Motion.toggle(opening: !open) { open.toggle() } }
                    .buttonStyle(.acornLink(.acornCallout))
            }
        }
    }
}

struct QuickReplyField: View {
    var prompt: String
    var send: (String) async throws -> Void
    var cancel: () -> Void
    @State private var text = ""
    @State private var sending = false
    @State private var error: AcornError?
    @FocusState private var focused: Bool

    init(_ prompt: String, send: @escaping (String) async throws -> Void, cancel: @escaping () -> Void) {
        self.prompt = prompt
        self.send = send
        self.cancel = cancel
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(alignment: .bottom, spacing: Space.s) {
                TextField(prompt, text: $text, axis: .vertical)
                    .textFieldStyle(.plain)
                    .font(.acornBody)
                    .lineLimit(1...8)
                    .focused($focused)
                    .onSubmit(submit)
                    .disabled(sending)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.vertical, 5)
                Button(action: submit) {
                    HStack(spacing: 5) {
                        if sending { ProgressView().controlSize(.mini) }
                        Text("Send")
                    }
                }
                .buttonStyle(.acornPrimary(small: true))
                .disabled(text.trimmed.isEmpty || sending)
            }
            .padding(.leading, 10).padding(.trailing, 5).padding(.vertical, 5)
            .acornSurface(AcornColor.sunken, radius: Radius.m)
            if let error { ErrorMessageView(error) }
        }
        .onChange(of: focused) { was, now in
            if was, !now, text.trimmed.isEmpty, !sending { cancel() }
        }
        .onAppear { focused = true }
        #if os(macOS)
        .onExitCommand(perform: cancel)
        #endif
    }

    private func submit() {
        let message = text.trimmed
        guard !message.isEmpty, !sending else { return }
        sending = true
        error = nil
        Task {
            do {
                try await send(message)
                Haptics.success()
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            sending = false
        }
    }
}
