#if os(iOS)
import SwiftUI
import Vision
import VisionKit

/// Scans the `acorn://pair?...` QR code shown by `acorn pair`.
struct QRScannerSheet: View {
    var onFound: (URL) -> Void
    @Environment(\.dismiss) private var dismiss
    /// The camera did not start, or stopped by itself.
    @State private var failed = false

    var body: some View {
        NavigationStack {
            Group {
                if !failed, DataScannerViewController.isSupported, DataScannerViewController.isAvailable {
                    ZStack {
                        QRScannerRepresentable(onFound: onFound, onFailure: { failed = true }).ignoresSafeArea()
                        RoundedRectangle(cornerRadius: Radius.xl, style: .continuous)
                            .strokeBorder(.white.opacity(0.9), style: StrokeStyle(lineWidth: 3, dash: [18, 10]))
                            .frame(width: 240, height: 240)
                        VStack {
                            Spacer()
                            Text("Point at the QR code from `acorn pair`")
                                .font(.acornCallout.weight(.medium))
                                .padding(.horizontal, 14).padding(.vertical, 8)
                                .acornFloating(in: Capsule())
                                .padding(.bottom, 40)
                        }
                    }
                } else {
                    EmptyStateView(symbol: "camera.fill", title: String(localized: "Camera not available"),
                                   message: String(localized: "Allow camera access in Settings, or type the address and code instead."))
                }
            }
            .navigationTitle("Scan Pairing Code")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
        }
    }
}

struct QRScannerRepresentable: UIViewControllerRepresentable {
    var onFound: (URL) -> Void
    var onFailure: () -> Void

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let vc = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])], qualityLevel: .balanced,
                                           isHighFrameRateTrackingEnabled: false, isHighlightingEnabled: true)
        vc.delegate = context.coordinator
        // A view cannot change the state of its sheet while it is made.
        do { try vc.startScanning() } catch { Task { onFailure() } }
        return vc
    }

    func updateUIViewController(_ vc: DataScannerViewController, context: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator(onFound: onFound, onFailure: onFailure) }

    final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        let onFound: (URL) -> Void
        let onFailure: () -> Void
        var done = false
        init(onFound: @escaping (URL) -> Void, onFailure: @escaping () -> Void) {
            self.onFound = onFound
            self.onFailure = onFailure
        }

        func dataScanner(_ scanner: DataScannerViewController, becameUnavailableWithError error: DataScannerViewController.ScanningUnavailable) { onFailure() }

        func dataScanner(_ scanner: DataScannerViewController, didAdd items: [RecognizedItem], allItems: [RecognizedItem]) {
            guard !done else { return }
            for item in items {
                if case .barcode(let code) = item, let s = code.payloadStringValue, let url = URL(string: s), case .pair? = DeepLink(url: url) {
                    done = true
                    Haptics.success()
                    scanner.stopScanning()
                    onFound(url)
                    return
                }
            }
        }
    }
}
#endif
