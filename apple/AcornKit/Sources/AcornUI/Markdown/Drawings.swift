import AcornBlob
import AcornKit
import Foundation
import ImageIO
import SwiftUI
import WebKit

/// A diagram, a formula or a small HTML result as a picture.
final class Drawing: Equatable, Sendable {
    let image: CGImage
    /// In points.
    let size: CGSize
    /// How far a formula reaches below the line it stands on.
    let depth: CGFloat

    init(image: CGImage, size: CGSize, depth: CGFloat = 0) {
        self.image = image
        self.size = size
        self.depth = depth
    }

    static func == (a: Drawing, b: Drawing) -> Bool { a === b }

    var scale: CGFloat { size.width > 0 ? CGFloat(image.width) / size.width : 1 }
    var picture: Image { Image(decorative: image, scale: scale) }

    var png: Data? {
        let out = NSMutableData()
        guard let d = CGImageDestinationCreateWithData(out, "public.png" as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(d, image, nil)
        return CGImageDestinationFinalize(d) ? out as Data : nil
    }
}

struct DrawingError: Error, Equatable { var message: String }

/// Draws Mermaid, LaTeX and HTML in one hidden web view and keeps the
/// pictures. The web view is the pages' sandbox: no network, no files, no
/// storage. A row of the thread shows a picture, never a web view.
final class Drawings {
    static let shared = Drawings()

    enum Job: Hashable {
        case mermaid(String)
        case math(String, block: Bool, size: CGFloat, color: String)
        case html(String, width: CGFloat)
    }

    /// Colours and scale a picture is made with.
    struct Look: Hashable {
        var dark: Bool
        var theme: AcornTheme
        /// The text size of the app (Mac), 1 is the normal one.
        var text = TextScale.current

        init(_ scheme: ColorScheme) {
            dark = scheme == .dark
            theme = AcornTheme.current
        }
    }

    private struct Key: Hashable { var job: Job; var look: Look }
    private final class Box { let result: Result<Drawing, DrawingError>; init(_ r: Result<Drawing, DrawingError>) { result = r } }

    private var kept: [Key: Box] = [:]
    private var order: [Key] = []
    private var bytes = 0
    private var running: [Key: Task<Result<Drawing, DrawingError>, Never>] = [:]
    /// One after the other: they share the web view.
    private var last: Task<Void, Never>?
    private var drawer: Stage?
    private var htmlStage: Stage?
    private var loaded: Set<String> = []
    private var release: Task<Void, Never>?
    private let mostBytes = 96 << 20

    func cached(_ job: Job, _ look: Look) -> Result<Drawing, DrawingError>? { kept[Key(job: job, look: look)]?.result }

    func draw(_ job: Job, _ look: Look) async -> Result<Drawing, DrawingError> {
        let key = Key(job: job, look: look)
        if let hit = kept[key] { return hit.result }
        if let task = running[key] { return await task.value }
        let before = last
        let task = Task { () -> Result<Drawing, DrawingError> in
            await before?.value
            let result = await self.timed(job, look)
            self.keep(key, result)
            self.running[key] = nil
            return result
        }
        running[key] = task
        last = Task { _ = await task.value }
        return await task.value
    }

    private func keep(_ key: Key, _ result: Result<Drawing, DrawingError>) {
        func cost(_ b: Box?) -> Int { (try? b?.result.get()).map { $0.image.bytesPerRow * $0.image.height } ?? 0 }
        kept[key] = Box(result)
        order.append(key)
        bytes += cost(kept[key])
        while bytes > mostBytes || order.count > 600, order.count > 1 {
            let old = order.removeFirst()
            bytes -= cost(kept[old])
            kept[old] = nil
        }
    }

    // MARK: The web view

    /// A diagram that never ends takes its web view with it, not the app.
    private func timed(_ job: Job, _ look: Look) async -> Result<Drawing, DrawingError> {
        release?.cancel()
        let result = await withCheckedContinuation { (done: CheckedContinuation<Result<Drawing, DrawingError>, Never>) in
            var open = true
            func finish(_ r: Result<Drawing, DrawingError>) {
                guard open else { return }
                open = false
                done.resume(returning: r)
            }
            let work = Task { () in
                do { finish(.success(try await self.make(job, look))) } catch let e as DrawingError { finish(.failure(e)) } catch {
                    finish(.failure(DrawingError(message: "It could not be drawn.")))
                }
            }
            Task {
                try? await Task.sleep(for: .seconds(15))
                guard open else { return }
                work.cancel()
                self.drop()
                finish(.failure(DrawingError(message: "Drawing it took too long.")))
            }
        }
        release = Task {
            try? await Task.sleep(for: .seconds(90))
            if !Task.isCancelled { self.drop() }
        }
        return result
    }

    private func drop() {
        drawer?.close()
        drawer = nil
        htmlStage?.close()
        htmlStage = nil
        loaded = []
    }

    /// One hidden web view. No function here holds the view while a script
    /// runs: when `close()` lets go of it, a script that never ends dies with
    /// it and the waiting call returns with an error.
    private final class Stage: NSObject, WKNavigationDelegate {
        private(set) var view: WKWebView?
        private var done: ((Result<Void, any Error>) -> Void)?
        private static let gone = DrawingError(message: "It could not be drawn.")

        init(width: CGFloat, height: CGFloat, rules: WKContentRuleList?) {
            super.init()
            let config = PageWebView.makeConfiguration()
            if let rules { config.userContentController.add(rules) }
            let w = WKWebView(frame: CGRect(x: 0, y: 0, width: width, height: height), configuration: config)
            w.navigationDelegate = self
            #if os(iOS)
            // Else the page starts under the clock, and its picture with it.
            w.scrollView.contentInsetAdjustmentBehavior = .never
            #endif
            #if os(iOS)
            // Without a window iOS puts the web view to sleep. Behind everything, not to be touched.
            if let window = UIApplication.shared.connectedScenes.compactMap({ ($0 as? UIWindowScene)?.keyWindow }).first {
                w.isUserInteractionEnabled = false
                w.accessibilityElementsHidden = true
                window.insertSubview(w, at: 0)
            }
            #endif
            view = w
        }

        func close() {
            view?.navigationDelegate = nil
            view?.stopLoading()
            view?.removeFromSuperview()
            view = nil
            finish(.failure(Self.gone))
        }

        /// Loads HTML and waits until it stands. Nothing in it may lead away.
        func load(_ html: String) async throws {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, any Error>) in
                guard let view else { return c.resume(throwing: Self.gone) }
                done = { c.resume(with: $0) }
                view.loadHTMLString(PageSandbox.wrap(html), baseURL: nil)
            }
        }

        func run(_ script: String) async throws -> Any? {
            struct Value: @unchecked Sendable { var v: Any? }
            return try await withCheckedThrowingContinuation { (c: CheckedContinuation<Value, any Error>) in
                guard let view else { return c.resume(throwing: Self.gone) }
                view.evaluateJavaScript(script) { v, e in if let e { c.resume(throwing: e) } else { c.resume(returning: Value(v: v)) } }
            }.v
        }

        /// The body of an async function; waits for its promise.
        func call(_ body: String, _ arguments: [String: Any] = [:]) async throws -> Any? {
            struct Value: @unchecked Sendable { var v: Any? }
            return try await withCheckedThrowingContinuation { (c: CheckedContinuation<Value, any Error>) in
                guard let view else { return c.resume(throwing: Self.gone) }
                view.callAsyncJavaScript(body, arguments: arguments, in: nil, in: .page) { r in c.resume(with: r.map { Value(v: $0) }) }
            }.v
        }

        func snapshot(_ size: CGSize) async throws -> CGImage {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<CGImage, any Error>) in
                guard let view else { return c.resume(throwing: Self.gone) }
                let shot = WKSnapshotConfiguration()
                shot.rect = CGRect(origin: .zero, size: size)
                shot.afterScreenUpdates = true
                view.takeSnapshot(with: shot) { image, _ in
                    #if os(macOS)
                    let cg = image?.cgImage(forProposedRect: nil, context: nil, hints: nil)
                    #else
                    let cg = image?.cgImage
                    #endif
                    if let cg { c.resume(returning: cg) } else { c.resume(throwing: Self.gone) }
                }
            }
        }

        private func finish(_ r: Result<Void, any Error>) { let d = done; done = nil; d?(r) }
        func webView(_ w: WKWebView, didFinish navigation: WKNavigation!) { finish(.success(())) }
        func webView(_ w: WKWebView, didFail navigation: WKNavigation!, withError error: any Error) { finish(.failure(error)) }
        func webView(_ w: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: any Error) { finish(.failure(error)) }
        func webViewWebContentProcessDidTerminate(_ w: WKWebView) { finish(.failure(Self.gone)) }
        func webView(_ w: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
            done != nil && PageSandbox.decide(action.request.url) == .allow ? .allow : .cancel
        }
    }

    /// The web view with a drawing script in it.
    private func ready(_ script: String) async throws -> Stage {
        if drawer?.view == nil {
            let stage = Stage(width: 1200, height: 900, rules: await PageWebView.blockRules())
            drawer = stage
            loaded = []
            try await stage.load("<!doctype html><html><head><style>body{margin:0;font-family:-apple-system,system-ui}</style></head><body><div id='stage'></div></body></html>")
            _ = try await stage.run(Self.toPNG)
        }
        guard let stage = drawer else { throw DrawingError(message: "It could not be drawn.") }
        if !loaded.contains(script) {
            guard let url = Bundle.module.url(forResource: script, withExtension: "js", subdirectory: "Drawing"),
                  let source = await Task.detached(operation: { try? String(contentsOf: url, encoding: .utf8) }).value else { throw DrawingError(message: "The drawing script is missing.") }
            if let first = Self.before[script] { _ = try await stage.run(first) }
            _ = try await stage.run(source + "\n;0")
            if script == "mathjax-tex-svg" { _ = try await stage.call("await MathJax.startup.promise; return 1") }
            loaded.insert(script)
        }
        return stage
    }

    private static let before = ["mathjax-tex-svg": """
        window.MathJax = { startup: { typeset: false }, svg: { fontCache: 'none' },
          options: { enableMenu: false, enableAssistiveMml: false },
          loader: { load: [] },
          tex: { packages: ['base','ams','newcommand','boldsymbol','braket','cancel','cases','color','mathtools','mhchem','noerrors','noundefined','physics','textmacros','unicode','upgreek','bbox','centernot','gensymb','textcomp'],
                 maxMacros: 1000, maxBuffer: 20480 } }; 0
        """]

    /// SVG to PNG, inside the web view.
    private static let toPNG = """
        window.acornPNG = async function(svg, w, h, scale) {
          const img = new Image();
          img.width = w * scale; img.height = h * scale;
          const src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg);
          await new Promise((ok, no) => { img.onload = ok; img.onerror = () => no(new Error('picture')); img.src = src; });
          const c = document.createElement('canvas');
          c.width = Math.ceil(w * scale); c.height = Math.ceil(h * scale);
          c.getContext('2d').drawImage(img, 0, 0, c.width, c.height);
          return c.toDataURL('image/png').split(',')[1];
        }; 0
        """

    private func make(_ job: Job, _ look: Look) async throws -> Drawing {
        switch job {
        case .math(let tex, let block, let size, let color):
            guard tex.utf8.count < 8000 else { throw DrawingError(message: "The formula is too long.") }
            let stage = try await ready("mathjax-tex-svg")
            let answer = try await stage.call("""
                MathJax.texReset();
                const box = await MathJax.tex2svgPromise(tex, { display: block, em: 16, ex: 8, containerWidth: 100000 });
                const svg = box.querySelector('svg');
                const bad = svg.querySelector('[data-mml-node="merror"]');
                if (bad) return { error: bad.getAttribute('data-mjx-error') || 'This is not LaTeX.' };
                const v = svg.getAttribute('viewBox').split(' ').map(Number), k = size / 1000;
                const pad = 1, w = v[2] * k + 2 * pad, h = v[3] * k + 2 * pad;
                if (!(w > 2) || w > 6000 || h > 4000) return { error: 'size' };
                svg.setAttribute('viewBox', [v[0] - pad / k, v[1] - pad / k, v[2] + 2 * pad / k, v[3] + 2 * pad / k].join(' '));
                svg.setAttribute('width', w); svg.setAttribute('height', h);
                svg.style.color = color; svg.setAttribute('color', color);
                const scale = Math.min(3, 4000 / Math.max(w, h));
                return { w, h, d: (v[1] + v[3]) * k + pad, png: await acornPNG(new XMLSerializer().serializeToString(svg), w, h, scale) };
                """, ["tex": tex, "block": block, "size": size * 1.13, "color": color])
            return try await drawing(answer)
        case .mermaid(let source):
            guard source.utf8.count < 40_000 else { throw DrawingError(message: "The diagram is too long.") }
            let stage = try await ready("mermaid.min")
            let answer = try await stage.call("""
                const stage = document.getElementById('stage');
                stage.innerHTML = '';
                mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'base', htmlLabels: false, suppressErrorRendering: true,
                  flowchart: { htmlLabels: false, useMaxWidth: false, padding: 12 }, class: { htmlLabels: false, useMaxWidth: false }, sequence: { useMaxWidth: false }, gantt: { useMaxWidth: false, useWidth: 760 },
                  state: { useMaxWidth: false }, er: { useMaxWidth: false }, pie: { useMaxWidth: false }, journey: { useMaxWidth: false }, mindmap: { useMaxWidth: false }, timeline: { useMaxWidth: false },
                  gitGraph: { useMaxWidth: false }, quadrantChart: { useMaxWidth: false }, xyChart: { useMaxWidth: false }, sankey: { useMaxWidth: false }, block: { useMaxWidth: false },
                  secure: ['secure','securityLevel','startOnLoad','maxTextSize','suppressErrorRendering','maxEdges','htmlLabels','theme','themeVariables','themeCSS','fontFamily'],
                  fontFamily: '-apple-system, system-ui, sans-serif', themeVariables: vars });
                let svg;
                try { svg = (await mermaid.render('d' + Date.now(), source, stage)).svg; }
                catch (e) { return { error: String(e && e.message || e).split('\\n').slice(0, 4).join('\\n') }; }
                stage.innerHTML = svg;
                const el = stage.querySelector('svg');
                const v = (el.getAttribute('viewBox') || '').split(/[ ,]+/).map(Number);
                const b = el.getBoundingClientRect();
                const w = (v[2] > 0 ? v[2] : b.width) * zoom, h = (v[3] > 0 ? v[3] : b.height) * zoom;
                el.setAttribute('width', w); el.setAttribute('height', h);
                // Without HTML labels Mermaid sets the words of a round mindmap node beside its middle.
                for (const n of el.querySelectorAll('g.mindmap-node')) {
                  const label = n.querySelector('g.label'), shape = [...n.querySelectorAll('circle,rect,path,polygon')].find(x => !label || !label.contains(x));
                  if (!label || !shape) continue;
                  const a = shape.getBoundingClientRect(), t = label.getBoundingClientRect(), k = n.getScreenCTM().a || 1;
                  const dx = (a.x + a.width / 2 - t.x - t.width / 2) / k, dy = (a.y + a.height / 2 - t.y - t.height / 2) / k;
                  if (Math.abs(dx) > 1 || Math.abs(dy) > 1) label.setAttribute('transform', `translate(${dx},${dy}) ` + (label.getAttribute('transform') || ''));
                }
                el.style.maxWidth = 'none'; el.style.backgroundColor = 'transparent';
                const scale = Math.max(0.5, Math.min(2.5, 4600 / Math.max(w, h)));
                const text = new XMLSerializer().serializeToString(el);
                stage.innerHTML = '';
                return { w, h, d: 0, png: await acornPNG(text, w, h, scale) };
                """, ["source": source, "vars": Self.mermaidColors(look), "zoom": look.text])
            return try await drawing(answer)
        case .html(let html, let width):
            // A web view of its own: a script in it must not reach the next picture.
            let stage = Stage(width: width, height: 400, rules: await PageWebView.blockRules())
            htmlStage = stage
            defer { stage.close(); htmlStage = nil }
            #if os(macOS)
            stage.view?.appearance = NSAppearance(named: look.dark ? .darkAqua : .aqua)
            #else
            stage.view?.overrideUserInterfaceStyle = look.dark ? .dark : .light
            #endif
            stage.view?.pageZoom = look.text
            try await stage.load(HTMLResult.document(html, look))
            // Scripts that draw a moment after the load.
            try await Task.sleep(for: .milliseconds(350))
            let tall = try await stage.run(HTMLResult.measure) as? Double ?? 200
            let size = CGSize(width: width, height: min(max((CGFloat(tall) * look.text).rounded(.up), 40), HTMLResult.maxHeight * look.text))
            stage.view?.frame.size = size
            try await Task.sleep(for: .milliseconds(120))
            return Drawing(image: try await stage.snapshot(size), size: size)
        }
    }

    private func drawing(_ answer: Any?) async throws -> Drawing {
        guard let d = answer as? [String: Any] else { throw DrawingError(message: "It could not be drawn.") }
        if let error = d["error"] as? String { throw DrawingError(message: error) }
        guard let w = d["w"] as? Double, let h = d["h"] as? Double, let png = d["png"] as? String else { throw DrawingError(message: "It could not be drawn.") }
        let image = await Task.detached { () -> CGImage? in
            guard let data = Data(base64Encoded: png), let s = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
            return CGImageSourceCreateImageAtIndex(s, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary)
        }.value
        guard let image else { throw DrawingError(message: "It could not be drawn.") }
        return Drawing(image: image, size: CGSize(width: w, height: h), depth: (d["d"] as? Double).map { CGFloat($0) } ?? 0)
    }

    // MARK: Colours

    private static func mermaidColors(_ look: Look) -> [String: Any] {
        func hex(_ c: Color, _ alpha: Double = 1) -> String { c.hex(dark: look.dark, over: AcornColor.surface, alpha: alpha) }
        let ink = hex(AcornColor.ink), line = hex(AcornColor.inkTertiary), node = hex(AcornColor.accent, look.dark ? 0.22 : 0.11), border = hex(AcornColor.accent, 0.6)
        let page = hex(AcornColor.surface)
        var v: [String: Any] = [
            "darkMode": look.dark, "background": page, "fontSize": "14px", "fontFamily": "-apple-system, system-ui, sans-serif",
            "primaryColor": node, "primaryTextColor": ink, "primaryBorderColor": border,
            "secondaryColor": hex(AcornColor.sky, look.dark ? 0.25 : 0.14), "secondaryTextColor": ink, "secondaryBorderColor": hex(AcornColor.sky, 0.6),
            "tertiaryColor": hex(AcornColor.moss, look.dark ? 0.25 : 0.14), "tertiaryTextColor": ink, "tertiaryBorderColor": hex(AcornColor.moss, 0.6),
            "lineColor": line, "textColor": ink, "titleColor": ink, "mainBkg": node, "nodeBorder": border, "nodeTextColor": ink,
            "clusterBkg": hex(AcornColor.ink, 0.035), "clusterBorder": hex(AcornColor.ink, 0.2), "edgeLabelBackground": page,
            "actorBkg": node, "actorBorder": border, "actorTextColor": ink, "actorLineColor": line, "signalColor": hex(AcornColor.inkSecondary), "signalTextColor": ink,
            "labelBoxBkgColor": node, "labelBoxBorderColor": border, "labelTextColor": ink, "loopTextColor": ink,
            "noteBkgColor": hex(AcornColor.amber, look.dark ? 0.25 : 0.16), "noteTextColor": ink, "noteBorderColor": hex(AcornColor.amber, 0.55),
            "activationBkgColor": hex(AcornColor.accent, 0.3), "activationBorderColor": border, "sequenceNumberColor": page,
            "sectionBkgColor": hex(AcornColor.ink, 0.05), "altSectionBkgColor": page, "sectionBkgColor2": hex(AcornColor.ink, 0.05), "gridColor": hex(AcornColor.ink, 0.15),
            "taskBkgColor": hex(AcornColor.accent, 0.35), "taskBorderColor": border, "taskTextColor": ink, "taskTextDarkColor": ink, "taskTextLightColor": ink, "taskTextOutsideColor": ink,
            "activeTaskBkgColor": hex(AcornColor.sky, 0.4), "activeTaskBorderColor": hex(AcornColor.sky, 0.7), "doneTaskBkgColor": hex(AcornColor.ink, 0.14), "doneTaskBorderColor": hex(AcornColor.ink, 0.25),
            "critBkgColor": hex(AcornColor.rust, 0.35), "critBorderColor": hex(AcornColor.rust, 0.7), "todayLineColor": hex(AcornColor.rust),
            "rowOdd": page, "rowEven": hex(AcornColor.ink, 0.04), "attributeBackgroundColorOdd": page, "attributeBackgroundColorEven": hex(AcornColor.ink, 0.04),
            "pieStrokeColor": page, "pieOuterStrokeColor": page, "pieStrokeWidth": "2px", "pieOpacity": "1", "pieTitleTextColor": ink, "pieLegendTextColor": ink, "pieSectionTextColor": ink,
            "errorBkgColor": page, "errorTextColor": ink,
        ]
        let hues = [AcornColor.accent, AcornColor.sky, AcornColor.moss, AcornColor.amber, AcornColor.plum, AcornColor.rust]
        for i in 0..<12 {
            let soft = hex(hues[i % hues.count], (look.dark ? 0.42 : 0.3) - (i >= 6 ? 0.14 : 0))
            v["cScale\(i)"] = soft
            v["cScaleLabel\(i)"] = ink
            v["cScaleInv\(i)"] = hex(hues[i % hues.count], 0.7)
            v["pie\(i + 1)"] = soft
            if i < 8 { v["git\(i)"] = hex(hues[i % hues.count]); v["gitBranchLabel\(i)"] = page; v["fillType\(i)"] = soft }
        }
        v["commitLabelColor"] = ink
        v["commitLabelBackground"] = hex(AcornColor.ink, 0.06)
        v["tagLabelColor"] = ink
        v["tagLabelBackground"] = node
        v["tagLabelBorder"] = border
        return v
    }
}

extension Color {
    /// `#rrggbb` as the colour shows on one side of the theme, laid over an
    /// opaque page (web views and pictures know no dynamic colours).
    func hex(dark: Bool, over page: Color = AcornColor.canvas, alpha: Double = 1) -> String {
        func parts(_ c: Color) -> (r: Double, g: Double, b: Double, a: Double) {
            var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
            #if os(macOS)
            NSAppearance(named: dark ? .darkAqua : .aqua)?.performAsCurrentDrawingAppearance {
                NSColor(c).usingColorSpace(.sRGB)?.getRed(&r, green: &g, blue: &b, alpha: &a)
            }
            #else
            UIColor(c).resolvedColor(with: UITraitCollection(userInterfaceStyle: dark ? .dark : .light)).getRed(&r, green: &g, blue: &b, alpha: &a)
            #endif
            return (Double(r), Double(g), Double(b), Double(a))
        }
        func over(_ top: (r: Double, g: Double, b: Double, a: Double), _ k: Double, _ under: (r: Double, g: Double, b: Double, a: Double)) -> (r: Double, g: Double, b: Double, a: Double) {
            let a = top.a * k
            return (top.r * a + under.r * (1 - a), top.g * a + under.g * (1 - a), top.b * a + under.b * (1 - a), 1)
        }
        let base = dark ? 0.09 : 1.0
        let below = over(parts(page), 1, (base, base, base, 1))
        let c = over(parts(self), alpha, below)
        func byte(_ v: Double) -> Int { Int((min(max(v, 0), 1) * 255).rounded()) }
        return String(format: "#%02x%02x%02x", byte(c.r), byte(c.g), byte(c.b))
    }
}
