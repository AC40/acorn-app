import SwiftUI

@Observable
final class LinkPreviews {
    static let shared = LinkPreviews()

    struct Shown: Equatable {
        var title: String
        var site: String
        var icon: Image?
    }

    private var found: [String: Shown] = [:]
    @ObservationIgnored private var asked: Set<String> = []
    @ObservationIgnored private var off = false

    private func key(_ url: URL, _ api: APIClient) -> String { api.baseURL.absoluteString + " " + url.absoluteString }

    func shown(_ url: URL, api: APIClient) -> Shown? { found[key(url, api)] }

    func load(_ url: URL, api: APIClient) async {
        let key = key(url, api)
        guard !off, found[key] == nil, asked.insert(key).inserted else { return }
        do {
            let p = try await api.linkPreview(url)
            let title = p.title.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !title.isEmpty else { return }
            var icon: Image?
            if let path = p.icon, path.hasPrefix("/"), let data = try? await api.download(serverPath: path) { icon = Pictures.decode(data, maxPixel: 64)?.image }
            if found.count > 600 {
                found = [:]
                asked = []
            }
            found[key] = Shown(title: title, site: p.site, icon: icon)
        } catch {
            switch AcornError.from(error).code {
            case "previews_off": off = true; asked.remove(key)
            case "no_preview": break
            default: asked.remove(key)
            }
        }
    }

    func changed(on: Bool) {
        off = !on
        asked = []
        if !on { found = [:] }
    }
}

extension EnvironmentValues {
    @Entry var linkPreviews = false
}

extension View {
    func linkPreviews(for bot: Bot, finished: Bool) -> some View {
        environment(\.linkPreviews, finished && bot.permissions.network)
    }
}

struct LinkPreviewSwitch: View {
    @Environment(AcornStore.self) private var store
    @State private var on: Bool?

    var body: some View {
        Toggle("Link previews", isOn: Binding(get: { on ?? false }, set: { set($0) }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            .disabled(on == nil)
            .accessibilityIdentifier("settings.linkPreviews")
            .task { do { on = try await store.api.linkPreviewsEnabled() } catch { store.report(error, inBackground: true) } }
    }

    static let note = String(localized: "Fetched by your server so sites don’t see your device.")

    private func set(_ new: Bool) {
        let old = on
        on = new
        Task {
            do {
                try await store.api.setLinkPreviews(new)
                LinkPreviews.shared.changed(on: new)
            } catch {
                on = old
                store.report(error)
            }
        }
    }
}
