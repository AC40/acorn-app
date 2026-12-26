import SwiftUI
import AcornKit

/// Whether the server looks for new prices of models.
struct PriceRefreshGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var settings: PriceSettings?
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            if let settings {
                SettingsGroup(String(localized: "Model prices")) {
                    SettingsRow(icon: "dollarsign.circle", title: String(localized: "New prices every day"),
                                subtitle: String(localized: "Your server loads the public list of models.dev, and sends nothing about you.") + (settings.asOf.map { " " + String(localized: "The prices are from \($0).") } ?? "")) {
                        Toggle("New prices every day", isOn: Binding(get: { settings.refresh }, set: { save($0) }))
                            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss).accessibilityIdentifier("about.prices")
                    }
                }
            }
            if let error { ErrorMessageView(error) }
        }
        .multilineTextAlignment(.leading)
        .task { do { settings = try await store.priceSettings() } catch { if !Task.isCancelled { self.error = AcornError.from(error) } } }
    }

    private func save(_ on: Bool) {
        let before = settings
        settings?.refresh = on
        error = nil
        Task {
            do { settings = try await store.savePriceSettings(PriceSettings(refresh: on)) } catch {
                settings = before
                self.error = AcornError.from(error)
            }
        }
    }
}
