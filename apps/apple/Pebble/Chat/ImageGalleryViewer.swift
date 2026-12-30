import SwiftUI

struct ImageGalleryViewer: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var presentation: ImageGalleryPresentation
    var onClose: () -> Void

    private enum PageLoadState {
        case loading
        case loaded(PlatformImage)
        case failed
    }

    private struct FeedbackBanner: Equatable {
        let message: String
        let isError: Bool
        let showOpenSettings: Bool
    }

    @State private var currentIndex: Int
    @State private var chromeVisible = true
    @State private var zoomScale: CGFloat = 1.0
    @State private var dismissDragY: CGFloat = 0
    @State private var loadStates: [String: PageLoadState] = [:]
    @State private var rawDataCache: [String: Data] = [:]
    @State private var inFlightLoads: [String: Task<Void, Never>] = [:]
    @State private var isDismissed = false
    @State private var retryEpochs: [String: Int] = [:]
    @State private var busyAction = false
    @State private var shareItem: HubExportedFileItem? = nil
    @State private var feedback: FeedbackBanner? = nil
    @State private var feedbackTask: Task<Void, Never>? = nil

    init(presentation: ImageGalleryPresentation, onClose: @escaping () -> Void) {
        self.presentation = presentation
        self.onClose = onClose
        let clamped = ImageGalleryBuilder.clampedIndex(presentation.initialIndex, count: presentation.items.count)
        _currentIndex = State(initialValue: clamped)
    }

    private var items: [ImageGalleryItem] { presentation.items }

    private var currentItem: ImageGalleryItem? {
        guard !items.isEmpty else { return nil }
        let idx = ImageGalleryBuilder.clampedIndex(currentIndex, count: items.count)
        return items[idx]
    }

    private var backdropOpacity: Double {
        guard dismissDragY > 0 else { return 1.0 }
        return max(0.25, 1.0 - Double(dismissDragY) / 360.0)
    }

    private var dismissScale: CGFloat {
        guard dismissDragY > 0 else { return 1.0 }
        return max(0.86, 1.0 - dismissDragY / 1400.0)
    }

    var body: some View {
        ZStack {
            Color.black.opacity(backdropOpacity)
                .ignoresSafeArea()

            if !items.isEmpty {
                PlatformGalleryPager(count: items.count, currentIndex: $currentIndex) { idx in
                    pageView(for: items[idx], isCurrent: idx == currentIndex)
                }
                .scaleEffect(dismissScale)
                .offset(y: dismissDragY)
            }

            if !platformIsTouch && items.count > 1 && chromeVisible {
                HStack {
                    Button { goPrev() } label: {
                        Image(systemName: "chevron.left")
                            .font(AppFont.font(.cardTitle, weight: .semibold))
                            .foregroundStyle(Color.white)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .background(Color.white.opacity(0.16), in: Circle())
                    }
                    .buttonStyle(.borderless)
                    .disabled(currentIndex <= 0)
                    .opacity(currentIndex <= 0 ? 0.28 : 1.0)
                    .accessibilityLabel(hub.t("imgPreviewPrev"))
                    .help(hub.t("imgPreviewPrev"))

                    Spacer()

                    Button { goNext() } label: {
                        Image(systemName: "chevron.right")
                            .font(AppFont.font(.cardTitle, weight: .semibold))
                            .foregroundStyle(Color.white)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .background(Color.white.opacity(0.16), in: Circle())
                    }
                    .buttonStyle(.borderless)
                    .disabled(currentIndex >= items.count - 1)
                    .opacity(currentIndex >= items.count - 1 ? 0.28 : 1.0)
                    .accessibilityLabel(hub.t("imgPreviewNext"))
                    .help(hub.t("imgPreviewNext"))
                }
                .padding(.horizontal, 16)
                .transition(.opacity)
            }

            VStack(spacing: 0) {
                if chromeVisible {
                    topBar
                        .transition(.opacity)
                }

                Spacer(minLength: 0)

                if let feedback {
                    feedbackView(feedback)
                        .padding(.bottom, 12)
                        .transition(.opacity)
                }

                if chromeVisible, let item = currentItem {
                    bottomBar(for: item)
                        .transition(.opacity)
                }
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(hub.t("imgPreviewTitle"))
        .hubImageSharePresenter($shareItem)
        .hubGalleryKeyboardShortcuts(
            onClose: onClose,
            onPrev: goPrev,
            onNext: goNext,
            onZoomIn: { applyZoom(zoomScale + 0.5) },
            onZoomOut: { applyZoom(zoomScale - 0.5) },
            onZoomReset: { applyZoom(1.0) },
            onCopy: { Task { await handleCopy() } },
            onSave: { Task { await handleSave() } }
        )
        .onChange(of: currentIndex) { _, nextIdx in
            zoomScale = 1.0
            dismissDragY = 0
            pruneCacheAndTasks(around: nextIdx)
            preloadNeighbors(around: nextIdx)
        }
        .onAppear {
            isDismissed = false
            preloadNeighbors(around: currentIndex)
        }
        .onDisappear {
            isDismissed = true
            feedbackTask?.cancel()
            feedbackTask = nil
            for task in inFlightLoads.values {
                task.cancel()
            }
            inFlightLoads.removeAll()
            rawDataCache.removeAll()
            loadStates.removeAll()
            FullResMediaImageCache.removeAll()
        }
    }

    @ViewBuilder
    private func pageView(for item: ImageGalleryItem, isCurrent: Bool) -> some View {
        let retry = retryEpochs[item.id] ?? 0
        let taskKey = "\(item.id)#\(retry)"
        let state = loadStates[item.id] ?? (item.localPreviewImage.map { .loaded($0) } ?? .loading)

        ZStack {
            Color.clear
                .contentShape(Rectangle())
                .onTapGesture { toggleChrome() }

            switch state {
            case let .loaded(img):
                PlatformZoomableImageCanvas(
                    image: img,
                    accessibilityLabel: item.alt ?? item.fileName,
                    zoomScale: isCurrent ? $zoomScale : .constant(1.0),
                    onSingleTap: toggleChrome,
                    onDismissDrag: { dy in
                        dismissDragY = dy
                    },
                    onDismissCommit: onClose
                )
            case .loading:
                ZStack {
                    if let thumb = cachedThumbnail(for: item) {
                        Image(platform: thumb)
                            .resizable()
                            .scaledToFit()
                            .opacity(0.65)
                    }
                    ProgressView()
                        .tint(Color.white)
                }
            case .failed:
                VStack(spacing: 12) {
                    Image(systemName: "photo")
                        .font(AppFont.font(.hero))
                        .foregroundStyle(p.stageMute)
                        .accessibilityHidden(true)
                    Text(hub.t("imgPreviewLoadFailed"))
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.stageText)
                    Button(hub.t("imgPreviewRetry")) {
                        loadStates[item.id] = .loading
                        retryEpochs[item.id] = retry + 1
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(Color.white)
                    .foregroundStyle(Color.black)
                    .controlSize(platformControlSize)
                }
                .padding(24)
            }
        }
        .task(id: taskKey) {
            await loadItem(item)
        }
    }

    private var topBar: some View {
        HStack(spacing: 12) {
            HStack(spacing: 8) {
                if items.count > 1 {
                    Text(hub.t("imgPreviewCounter", ["current": "\(currentIndex + 1)", "total": "\(items.count)"]))
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .monospacedDigit()
                        .foregroundStyle(Color.white)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 4)
                        .background(Color.white.opacity(0.16), in: Capsule())
                }
                if let item = currentItem {
                    Text(item.fileName)
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.stageMute)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }

            Spacer(minLength: 8)

            if !platformIsTouch {
                HStack(spacing: 4) {
                    Button { applyZoom(zoomScale - 0.5) } label: {
                        Image(systemName: "minus")
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(Color.white)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                    }
                    .buttonStyle(.borderless)
                    .disabled(zoomScale <= 1.01)
                    .opacity(zoomScale <= 1.01 ? 0.35 : 1.0)
                    .accessibilityLabel(hub.t("imgPreviewZoomOut"))
                    .help(hub.t("imgPreviewZoomOut"))

                    Button { applyZoom(1.0) } label: {
                        Text("\(Int(round(zoomScale * 100)))%")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .monospacedDigit()
                            .foregroundStyle(Color.white)
                            .padding(.horizontal, 6)
                            .frame(minHeight: platformMinHitTarget)
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel(hub.t("zoomReset"))
                    .help(hub.t("zoomReset"))

                    Button { applyZoom(zoomScale + 0.5) } label: {
                        Image(systemName: "plus")
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(Color.white)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                    }
                    .buttonStyle(.borderless)
                    .disabled(zoomScale >= 4.99)
                    .opacity(zoomScale >= 4.99 ? 0.35 : 1.0)
                    .accessibilityLabel(hub.t("imgPreviewZoomIn"))
                    .help(hub.t("imgPreviewZoomIn"))
                }
                .padding(.horizontal, 6)
                .background(Color.white.opacity(0.14), in: Capsule())
            }

            Button { onClose() } label: {
                Image(systemName: "xmark")
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(Color.white)
                    .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                    .background(Color.white.opacity(0.16), in: Circle())
            }
            .buttonStyle(.borderless)
            .accessibilityLabel(hub.t("close"))
            .help(hub.t("close"))
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .background(
            LinearGradient(
                colors: [Color.black.opacity(0.72), Color.black.opacity(0.0)],
                startPoint: .top,
                endPoint: .bottom
            )
            .ignoresSafeArea(edges: .top)
        )
    }

    @ViewBuilder
    private func bottomBar(for item: ImageGalleryItem) -> some View {
        HStack(spacing: platformIsTouch ? 20 : 12) {
            actionButton(systemImage: "arrow.down.circle", label: hub.t("save"), disabled: busyAction) {
                Task { await handleSave() }
            }

            if item.canForward, let msgId = item.messageId, let onForward = presentation.onForwardMessage {
                actionButton(systemImage: "arrowshape.turn.up.right", label: hub.t("msgForward"), disabled: busyAction) {
                    onClose()
                    onForward(msgId)
                }
            }

            actionButton(systemImage: "square.and.arrow.up", label: hub.t("imgPreviewShare"), disabled: busyAction) {
                Task { await handleShare() }
            }

            actionButton(systemImage: "doc.on.doc", label: hub.t("imgPreviewCopy"), disabled: busyAction) {
                Task { await handleCopy() }
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.horizontal, 16)
        .padding(.vertical, 14)
        .background(
            LinearGradient(
                colors: [Color.black.opacity(0.0), Color.black.opacity(0.76)],
                startPoint: .top,
                endPoint: .bottom
            )
            .ignoresSafeArea(edges: .bottom)
        )
    }

    private func actionButton(systemImage: String, label: String, disabled: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 6) {
                Image(systemName: systemImage)
                    .font(AppFont.font(.cardTitle))
                    .accessibilityHidden(true)
                if !platformIsTouch {
                    Text(label)
                        .font(AppFont.font(.secondary, weight: .semibold))
                }
            }
            .foregroundStyle(Color.white)
            .padding(.horizontal, platformIsTouch ? 0 : 14)
            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
            .background(Color.white.opacity(0.16), in: Capsule())
        }
        .buttonStyle(.borderless)
        .disabled(disabled)
        .opacity(disabled ? 0.45 : 1.0)
        .accessibilityLabel(label)
        .help(label)
    }

    @ViewBuilder
    private func feedbackView(_ banner: FeedbackBanner) -> some View {
        HStack(spacing: 10) {
            Text(banner.message)
                .font(AppFont.font(.secondary, weight: .semibold))
                .foregroundStyle(banner.isError ? p.stageText : Color.white)
            if banner.showOpenSettings, let settingsURL = platformAppSettingsURL {
                Button(hub.t("pushOpenSettings")) {
                    openSystemSettingsURL(settingsURL)
                }
                .buttonStyle(.borderedProminent)
                .tint(Color.white)
                .foregroundStyle(Color.black)
                .controlSize(platformControlSize)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(banner.isError ? p.danger.opacity(0.9) : p.stagePill, in: Capsule())
    }

    private func toggleChrome() {
        PebbleMotion.withMotion(PebbleMotion.fast, reduceMotion: reduceMotion) {
            chromeVisible.toggle()
        }
    }

    private func applyZoom(_ next: CGFloat) {
        let clamped = CGFloat(ImageGalleryBuilder.clampZoomScale(Double(next)))
        PebbleMotion.withMotion(PebbleMotion.view, reduceMotion: reduceMotion) {
            zoomScale = clamped
        }
    }

    private func goPrev() {
        guard currentIndex > 0 else { return }
        zoomScale = 1.0
        dismissDragY = 0
        currentIndex -= 1
    }

    private func goNext() {
        guard currentIndex + 1 < items.count else { return }
        zoomScale = 1.0
        dismissDragY = 0
        currentIndex += 1
    }

    private func cachedThumbnail(for item: ImageGalleryItem) -> PlatformImage? {
        if let local = item.localPreviewImage { return local }
        if let thumb = item.thumbURL {
            if let hit = AuthMediaImageCache.image(forKey: "\(hub.baseURL)|\(thumb)") { return hit }
        }
        if let url = item.url {
            if let hit = AuthMediaImageCache.image(forKey: "\(hub.baseURL)|\(url)") { return hit }
        }
        return nil
    }

    private func fullResCacheKey(for item: ImageGalleryItem) -> String {
        "\(hub.baseURL)|full|\(item.id)|\(item.url ?? "")"
    }

    private func fetchRawData(for item: ImageGalleryItem) async throws -> Data {
        if let local = item.localData, !local.isEmpty {
            return local
        }
        if let cached = rawDataCache[item.id] { return cached }
        guard let rawURL = item.url?.trimmingCharacters(in: .whitespacesAndNewlines), !rawURL.isEmpty else {
            throw HubError(message: hub.t("imgPreviewLoadFailed"))
        }
        let data: Data
        if item.requiresAuth {
            data = try await hub.fetchMediaData(rawURL)
        } else if let extURL = URL(string: rawURL) {
            let (fetched, resp) = try await URLSession.shared.data(from: extURL)
            if let http = resp as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
                throw HubError(message: hub.t("imgPreviewLoadFailed"))
            }
            data = fetched
        } else {
            throw HubError(message: hub.t("imgPreviewLoadFailed"))
        }
        guard !isDismissed && !Task.isCancelled else {
            throw CancellationError()
        }
        rawDataCache[item.id] = data
        ImageGalleryCachePolicy.evictRawDataCache(&rawDataCache, items: items, currentIndex: currentIndex)
        return data
    }

    private func pruneCacheAndTasks(around idx: Int) {
        let keep = ImageGalleryCachePolicy.retainedItemIDs(items: items, currentIndex: idx)
        for (id, task) in inFlightLoads where !keep.contains(id) {
            task.cancel()
            inFlightLoads.removeValue(forKey: id)
        }
        ImageGalleryCachePolicy.evictLoadStates(&loadStates, items: items, currentIndex: idx)
        ImageGalleryCachePolicy.evictRawDataCache(&rawDataCache, items: items, currentIndex: idx)
    }

    private func loadItem(_ item: ImageGalleryItem) async {
        guard !isDismissed && !Task.isCancelled else { return }
        if let existing = inFlightLoads[item.id] {
            await existing.value
            return
        }
        let task = Task { @MainActor in
            defer { inFlightLoads.removeValue(forKey: item.id) }
            let key = fullResCacheKey(for: item)
            if let cached = FullResMediaImageCache.image(forKey: key) {
                guard !isDismissed && !Task.isCancelled else { return }
                loadStates[item.id] = .loaded(cached)
                return
            }
            if let localData = item.localData, !localData.isEmpty {
                if let decoded = await decodeFullResolutionImage(from: localData), !isDismissed && !Task.isCancelled {
                    FullResMediaImageCache.insert(decoded, forKey: key)
                    loadStates[item.id] = .loaded(decoded)
                    return
                }
            }
            if let localImg = item.localPreviewImage, item.url == nil {
                guard !isDismissed && !Task.isCancelled else { return }
                loadStates[item.id] = .loaded(localImg)
                return
            }
            do {
                let data = try await fetchRawData(for: item)
                guard !isDismissed && !Task.isCancelled else { return }
                if let decoded = await decodeFullResolutionImage(from: data), !isDismissed && !Task.isCancelled {
                    FullResMediaImageCache.insert(decoded, forKey: key)
                    loadStates[item.id] = .loaded(decoded)
                    ImageGalleryCachePolicy.evictLoadStates(&loadStates, items: items, currentIndex: currentIndex)
                } else if !isDismissed && !Task.isCancelled {
                    loadStates[item.id] = .failed
                }
            } catch {
                if !isDismissed && !Task.isCancelled {
                    loadStates[item.id] = .failed
                }
            }
        }
        inFlightLoads[item.id] = task
        await task.value
    }

    private func preloadNeighbors(around idx: Int) {
        let candidates = [idx - 1, idx + 1].filter { $0 >= 0 && $0 < items.count }
        for targetIdx in candidates {
            let item = items[targetIdx]
            if loadStates[item.id] == nil && inFlightLoads[item.id] == nil {
                Task { await loadItem(item) }
            }
        }
    }

    private func showFeedback(_ message: String, isError: Bool = false, showOpenSettings: Bool = false) {
        feedbackTask?.cancel()
        PebbleMotion.withMotion(PebbleMotion.fast, reduceMotion: reduceMotion) {
            feedback = FeedbackBanner(message: message, isError: isError, showOpenSettings: showOpenSettings)
        }
        feedbackTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(showOpenSettings ? 3600 : 1900))
            guard !Task.isCancelled else { return }
            PebbleMotion.withMotion(PebbleMotion.fast, reduceMotion: reduceMotion) {
                feedback = nil
            }
        }
    }

    private func handleSave() async {
        guard let item = currentItem, !busyAction else { return }
        busyAction = true
        defer { busyAction = false }
        do {
            let data = try await fetchRawData(for: item)
            let outcome = await platformSaveImageToPhotosOrDisk(data: data, filename: item.fileName, mimeType: item.mimeType)
            switch outcome {
            case .savedPhotos:
                showFeedback(hub.t("imgPreviewSavedPhotos"))
            case .savedDisk:
                showFeedback(hub.t("imgPreviewSaved"))
            case .cancelled:
                break
            case .photoPermissionDenied:
                showFeedback(hub.t("imgPreviewPhotoDenied"), isError: true, showOpenSettings: true)
            case .failed:
                showFeedback(hub.t("imgPreviewSaveFailed"), isError: true)
            }
        } catch {
            showFeedback(hub.t("imgPreviewSaveFailed"), isError: true)
        }
    }

    private func handleCopy() async {
        guard let item = currentItem, !busyAction else { return }
        busyAction = true
        defer { busyAction = false }
        let loadedImg: PlatformImage? = {
            if case let .loaded(img) = loadStates[item.id] { return img }
            return item.localPreviewImage
        }()
        let data = try? await fetchRawData(for: item)
        let ok = platformCopyImageToClipboard(image: loadedImg, data: data, mimeType: item.mimeType)
        if ok {
            showFeedback(hub.t("imgPreviewCopied"))
        } else {
            showFeedback(hub.t("imgPreviewCopyFailed"), isError: true)
        }
    }

    private func handleShare() async {
        guard let item = currentItem, !busyAction else { return }
        busyAction = true
        defer { busyAction = false }
        do {
            let data = try await fetchRawData(for: item)
            shareItem = try await platformWriteTempImageFile(data: data, fileId: item.mediaId ?? item.id, filename: item.fileName)
        } catch {
            showFeedback(hub.t("imgPreviewShareFailed"), isError: true)
        }
    }
}
