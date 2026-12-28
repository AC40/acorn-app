import AcornKit
import AcornUI
import SwiftUI

#if os(macOS)
final class ShareViewController: NSViewController {
    private let model = ShareSheetModel()

    override func loadView() {
        AcornTheme.useShared()
        let size = AcornTheme.useSharedTextSize()
        view = NSHostingView(rootView: ShareSheetView(model: model).sharedAppearance().frame(width: size.width, height: size.height))
        preferredContentSize = size
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        begin()
    }
}
#else
final class ShareViewController: UIViewController {
    private let model = ShareSheetModel()

    override func viewDidLoad() {
        super.viewDidLoad()
        AcornTheme.useShared()
        view.backgroundColor = .clear
        let host = UIHostingController(rootView: ShareSheetView(model: model).sharedAppearance())
        addChild(host)
        host.view.frame = view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(host.view)
        host.didMove(toParent: self)
        begin()
    }
}
#endif

extension ShareViewController {
    private func begin() {
        let items = (extensionContext?.inputItems ?? []).compactMap { $0 as? NSExtensionItem }
        model.close = { [weak self] in self?.extensionContext?.completeRequest(returningItems: nil) }
        let model = model
        Task { await model.start { stage in await ShareExtractor(stage: stage).read(items) } }
    }
}
