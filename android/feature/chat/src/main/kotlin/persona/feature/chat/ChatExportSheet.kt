package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.layer.GraphicsLayer
import androidx.compose.ui.graphics.rememberGraphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.yield
import persona.core.designsystem.FeedbackNotice
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JBottomBar
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JChip
import persona.core.designsystem.JDivider
import persona.core.designsystem.JFullScreen
import persona.core.designsystem.JPage
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JToastHost
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.hardwareShortcutDismiss
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.operationFeedback
import persona.core.designsystem.rememberToastState
import persona.core.designsystem.resolve
import persona.core.designsystem.stableAlpha
import persona.feature.chat.media.MediaShare
import java.io.File
import kotlin.math.roundToInt

/**
 * Full-screen preview and permission-free PNG share sheet for picked chat messages (#9470).
 * Aligns with iOS `ChatExportSheet`: live phone-width rendered pages, Title and date toggle,
 * Include questions toggle (when picked replies have unselected questions), multi-page previews,
 * and system Share Sheet handoff (`ACTION_SEND` / `ACTION_SEND_MULTIPLE` via `FileProvider`).
 */
@Composable
internal fun ChatExportPage(
    title: String,
    agent: String,
    offersQuestions: Boolean,
    includeQuestions: Boolean,
    onToggleIncludeQuestions: (Boolean) -> Boolean,
    loadMessages: suspend (includeQuestions: Boolean) -> List<ExportMessage>,
    photos: AttachedPhotos? = null,
    preferences: ChatExportPreferences? = null,
    onDismiss: () -> Unit,
) {
    JFullScreen(onDismiss) {
        Box(Modifier.fillMaxSize().hardwareShortcutDismiss(onDismiss)) {
            ChatExportContent(
                title = title,
                agent = agent,
                offersQuestions = offersQuestions,
                includeQuestions = includeQuestions,
                onToggleIncludeQuestions = onToggleIncludeQuestions,
                loadMessages = loadMessages,
                photos = photos,
                preferences = preferences,
                onDismiss = onDismiss,
            )
        }
    }
}

private class ExportColorHolder(var value: ExportCanvasColors? = null)

private sealed interface ExportStageState {
    data object Idle : ExportStageState

    data class Phase1Blocks(
        val runId: Int,
        val blocks: List<ExportRenderBlock>,
        val markdownCache: ChatMarkdownCache,
        val widthDp: Float,
        val scale: Int,
    ) : ExportStageState

    data class Phase2Footers(
        val runId: Int,
        val plan: PlannedExportPages,
        val widthDp: Float,
        val scale: Int,
    ) : ExportStageState
}

/** [ChatExportPage] body, directly testable with controlled [maxPageHeightPxOverride] and [onShareFiles]. */
@Composable
internal fun ChatExportContent(
    title: String,
    agent: String,
    offersQuestions: Boolean,
    includeQuestions: Boolean,
    onToggleIncludeQuestions: (Boolean) -> Boolean,
    loadMessages: suspend (includeQuestions: Boolean) -> List<ExportMessage>,
    photos: AttachedPhotos? = null,
    preferences: ChatExportPreferences? = null,
    maxPageHeightPxOverride: Int? = null,
    onShareFiles: ((List<File>) -> Boolean)? = null,
    onDismiss: () -> Unit,
) {
    val context = LocalContext.current
    val resources = LocalResources.current
    val locale = currentLocale
    val density = LocalDensity.current
    val config = LocalConfiguration.current
    val dark = PersonaTheme.darkTheme
    val style = PersonaTheme.style
    val toast = rememberToastState()
    val scope = rememberCoroutineScope()
    val listState = rememberLazyListState()

    val resolvedPrefs = remember(context, preferences) {
        preferences ?: SharedPreferencesChatExportPreferences(context)
    }
    var showHeading by remember(resolvedPrefs) { mutableStateOf(resolvedPrefs.showHeading()) }
    var attempt by remember { mutableIntStateOf(0) }
    var working by remember { mutableStateOf(true) }
    var failed by remember { mutableStateOf<String?>(null) }
    var pages by remember { mutableStateOf<List<ExportPageFile>>(emptyList()) }
    var renderRevision by remember { mutableIntStateOf(0) }
    var stageState by remember { mutableStateOf<ExportStageState>(ExportStageState.Idle) }
    var stageLaidOutRun by remember { mutableIntStateOf(0) }
    var footerLaidOutRun by remember { mutableIntStateOf(0) }
    val resolvedColorsRef = remember { ExportColorHolder() }

    // Cache loaded message bodies by includeQuestions flag so toggling Title and date never re-fetches.
    val messageCache = remember { mutableMapOf<Boolean, List<ExportMessage>>() }
    val photoCache = remember { mutableMapOf<Boolean, Map<String, List<Bitmap>>>() }
    DisposableEffect(Unit) {
        onDispose {
            photoCache.values.forEach { map -> map.values.forEach { list -> list.forEach { if (!it.isRecycled) it.recycle() } } }
            photoCache.clear()
        }
    }

    val effectiveInclude = offersQuestions && includeQuestions
    val exportWidthDp = ExportPages.exportWidthDp(config.screenWidthDp.toFloat())
    val exportScale = ExportPages.exportScale(density.density)
    val exportWidthPx = (exportWidthDp * exportScale).roundToInt()
    val columnWidthPx = ((exportWidthDp - 2f * Tokens.Space.Standard.m.value - 2f * Tokens.Space.Standard.l.value) * exportScale)
        .roundToInt()
        .coerceAtLeast(1)

    // Kick off Phase 1 whenever options, theme, style, or retry count change.
    LaunchedEffect(effectiveInclude, showHeading, dark, style, exportWidthDp, exportScale, attempt) {
        working = true
        failed = null
        val runId = renderRevision + 1
        renderRevision = runId
        stageState = ExportStageState.Idle
        try {
            val resolvedMessages = messageCache[effectiveInclude] ?: loadMessages(effectiveInclude).also {
                messageCache[effectiveInclude] = it
            }
            if (resolvedMessages.isEmpty()) {
                pages = emptyList()
                working = false
                return@LaunchedEffect
            }
            val loadedPhotos = photoCache[effectiveInclude] ?: ChatExportRenderer.loadUserPhotos(
                messages = resolvedMessages,
                columnWidthPx = columnWidthPx,
                photos = photos,
            ).also { photoCache[effectiveInclude] = it }

            val subtitle = ExportSubtitle.format(resolvedMessages, agent, locale)
            val blocks = ChatExportRenderer.buildBlocks(
                messages = resolvedMessages,
                title = title,
                subtitle = subtitle,
                showHeading = showHeading,
                photosByMessageId = loadedPhotos,
            )
            val markdownCache = ChatExportRenderer.prewarmMarkdown(blocks)
            stageLaidOutRun = 0
            footerLaidOutRun = 0
            stageState = ExportStageState.Phase1Blocks(
                runId = runId,
                blocks = blocks,
                markdownCache = markdownCache,
                widthDp = exportWidthDp,
                scale = exportScale,
            )
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (e: Exception) {
            stageState = ExportStageState.Idle
            failed = operationFeedback(e).text.resolve(resources)
            working = false
        }
    }

    Box(Modifier.fillMaxSize().testTag("chat-export-page")) {
        // Hidden staging layer behind the opaque JPage so GraphicsLayers record reliably without clipping.
        when (val stage = stageState) {
            ExportStageState.Idle -> Unit
            is ExportStageState.Phase1Blocks -> key(stage.runId) {
                val blockLayers = List(stage.blocks.size) { rememberGraphicsLayer() }
                val singleFooterLayer = rememberGraphicsLayer()
                ExportBlockStage(
                    blocks = stage.blocks,
                    blockLayers = blockLayers,
                    singleFooterLayer = singleFooterLayer,
                    exportWidthDp = stage.widthDp,
                    exportScale = stage.scale,
                    dark = dark,
                    style = style,
                    markdownCache = stage.markdownCache,
                    onColorsResolved = { resolvedColorsRef.value = it },
                    onAllRecorded = {
                        if (stageLaidOutRun != stage.runId) stageLaidOutRun = stage.runId
                    },
                )
                LaunchedEffect(stage.runId, stageLaidOutRun) {
                    if (stageLaidOutRun != stage.runId) return@LaunchedEffect
                    yield()
                    try {
                        val colors = resolvedColorsRef.value ?: error("Export palette unresolved")
                        val singleFooterBmp = withContext(Dispatchers.Main) {
                            singleFooterLayer.toImageBitmap().asAndroidBitmap()
                        }
                        val (singleFooterPng, footerHeightPx) = ChatExportRenderer.encodeFooterPng(singleFooterBmp)
                        val roomPx = ChatExportRenderer.computeRoomPx(
                            widthPx = exportWidthPx,
                            scale = stage.scale,
                            footerHeightPx = footerHeightPx,
                            maxPageHeightPxOverride = maxPageHeightPxOverride,
                        )
                        val captured = ArrayList<CapturedExportBlock>(stage.blocks.size)
                        for (index in stage.blocks.indices) {
                            val block = stage.blocks[index]
                            val bmp = withContext(Dispatchers.Main) {
                                blockLayers[index].toImageBitmap().asAndroidBitmap()
                            }
                            val gapPx = (block.gapBeforeDp * stage.scale).roundToInt()
                            captured += ChatExportRenderer.captureToPng(bmp, gapPx, roomPx)
                        }
                        val plan = ChatExportRenderer.planPages(
                            capturedBlocks = captured,
                            footerProbeHeightPx = footerHeightPx,
                            widthPx = exportWidthPx,
                            scale = stage.scale,
                            colors = colors,
                            maxPageHeightPxOverride = maxPageHeightPxOverride,
                        )
                        if (plan.slicesByPage.size <= 1) {
                            val folder = ChatExportRenderer.outputFolder(context)
                            val written = ChatExportRenderer.writePages(plan, listOf(singleFooterPng), folder)
                            pages = written
                            stageState = ExportStageState.Idle
                            working = false
                        } else {
                            stageState = ExportStageState.Phase2Footers(
                                runId = stage.runId,
                                plan = plan,
                                widthDp = stage.widthDp,
                                scale = stage.scale,
                            )
                        }
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (e: Exception) {
                        stageState = ExportStageState.Idle
                        failed = e.localizedMessage?.takeIf(String::isNotBlank) ?: operationFeedback(e).text.resolve(resources)
                        working = false
                    }
                }
            }
            is ExportStageState.Phase2Footers -> key("footers-${stage.runId}") {
                val total = stage.plan.slicesByPage.size
                val footerLayers = List(total) { rememberGraphicsLayer() }
                ExportPagedFooterStage(
                    totalPages = total,
                    footerLayers = footerLayers,
                    exportWidthDp = stage.widthDp,
                    exportScale = stage.scale,
                    dark = dark,
                    style = style,
                    onAllRecorded = {
                        if (footerLaidOutRun != stage.runId) footerLaidOutRun = stage.runId
                    },
                )
                LaunchedEffect(stage.runId, footerLaidOutRun) {
                    if (footerLaidOutRun != stage.runId) return@LaunchedEffect
                    yield()
                    try {
                        val footerPngs = ArrayList<ByteArray>(total)
                        for (index in 0 until total) {
                            val footerBmp = withContext(Dispatchers.Main) {
                                footerLayers[index].toImageBitmap().asAndroidBitmap()
                            }
                            val (bytes, _) = ChatExportRenderer.encodeFooterPng(footerBmp)
                            footerPngs += bytes
                        }
                        val folder = ChatExportRenderer.outputFolder(context)
                        val written = ChatExportRenderer.writePages(stage.plan, footerPngs, folder)
                        pages = written
                        stageState = ExportStageState.Idle
                        working = false
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (e: Exception) {
                        stageState = ExportStageState.Idle
                        failed = e.localizedMessage?.takeIf(String::isNotBlank) ?: operationFeedback(e).text.resolve(resources)
                        working = false
                    }
                }
            }
        }

        // Foreground opaque preview page.
        JPage(
            title = stringResource(R.string.chat_export_title),
            onBack = onDismiss,
            bottomBar = {
                JBottomBar {
                    Column(
                        Modifier.fillMaxWidth(),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JCard(padding = Tokens.Space.flush) {
                            if (offersQuestions) {
                                JSwitchRow(
                                    title = stringResource(R.string.chat_export_include_questions),
                                    subtitle = stringResource(R.string.chat_export_include_questions_hint),
                                    checked = includeQuestions,
                                    onCheckedChange = { on ->
                                        if (!onToggleIncludeQuestions(on)) {
                                            toast.show(
                                                FeedbackNotice(
                                                    resources.getString(R.string.chat_export_select_limit, ForwardMessage.MOST),
                                                    style = FeedbackStyle.Error,
                                                ),
                                            )
                                        }
                                    },
                                    modifier = Modifier.testTag("export-toggle-questions"),
                                )
                                JDivider()
                            }
                            JSwitchRow(
                                title = stringResource(R.string.chat_export_title_and_date),
                                checked = showHeading,
                                onCheckedChange = { on ->
                                    showHeading = on
                                    resolvedPrefs.setShowHeading(on)
                                },
                                modifier = Modifier.testTag("export-toggle-heading"),
                            )
                        }
                        val shareLabel = if (pages.size > 1) {
                            stringResource(R.string.chat_export_share_count, pages.size)
                        } else {
                            stringResource(R.string.chat_export_share)
                        }
                        JButton(
                            text = shareLabel,
                            onClick = {
                                val files = pages.map { it.file }
                                val ok = onShareFiles?.invoke(files) ?: MediaShare.shareImageFiles(context, files)
                                if (!ok) {
                                    toast.show(
                                        FeedbackNotice(
                                            resources.getString(R.string.chat_viewer_share_failed),
                                            style = FeedbackStyle.Error,
                                        ),
                                    )
                                }
                            },
                            modifier = Modifier.fillMaxWidth().testTag("export-share-button"),
                            size = JButtonSize.Large,
                            icon = PersonaIcons.share,
                            enabled = !working && pages.isNotEmpty(),
                        )
                    }
                }
            },
        ) { padding ->
            Box(
                Modifier
                    .fillMaxSize()
                    .background(PersonaTheme.palette.background)
                    .padding(padding),
            ) {
                if (failed != null && !working) {
                    Column(
                        Modifier
                            .align(Alignment.Center)
                            .padding(Tokens.Space.xl),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                    ) {
                        Text(
                            text = stringResource(R.string.chat_export_failed),
                            style = PersonaTheme.type.bodyStrong,
                            color = PersonaTheme.palette.ink,
                            textAlign = TextAlign.Center,
                        )
                        Text(
                            text = failed.orEmpty(),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink2,
                            textAlign = TextAlign.Center,
                        )
                        JButton(
                            text = stringResource(R.string.chat_export_retry),
                            onClick = { attempt++ },
                            modifier = Modifier.testTag("export-retry-button"),
                            size = JButtonSize.Medium,
                            icon = PersonaIcons.retry,
                        )
                    }
                } else {
                    Column(Modifier.fillMaxSize().stableAlpha(if (working) 0.45f else 1f)) {
                        if (pages.size > 1) {
                            LazyRow(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .testTag("export-page-strip")
                                    .padding(top = Tokens.Space.s),
                                contentPadding = PaddingValues(horizontal = Tokens.Space.page),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            ) {
                                itemsIndexed(pages, key = { _, p -> "chip-${p.pageNumber}" }) { index, page ->
                                    JChip(
                                        text = "${page.pageNumber}/${page.totalPages}",
                                        selected = listState.firstVisibleItemIndex == index,
                                        onClick = { scope.launch { listState.animateScrollToItem(index) } },
                                        modifier = Modifier.testTag("export-page-chip-${page.pageNumber}"),
                                    )
                                }
                            }
                        }
                        LazyColumn(
                            state = listState,
                            modifier = Modifier.fillMaxSize().testTag("export-preview-list"),
                            contentPadding = PaddingValues(
                                horizontal = Tokens.Space.page,
                                vertical = Tokens.Space.m,
                            ),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                            horizontalAlignment = Alignment.CenterHorizontally,
                        ) {
                            itemsIndexed(pages, key = { _, page -> "${renderRevision}-${page.pageNumber}" }) { _, page ->
                                ExportPagePreviewCard(page = page, revision = renderRevision)
                            }
                        }
                    }
                    if (working) {
                        Column(
                            Modifier.align(Alignment.Center).testTag("export-working"),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            JSpinner()
                            Text(
                                text = stringResource(R.string.chat_export_generating),
                                style = PersonaTheme.type.caption,
                                color = PersonaTheme.palette.ink2,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
        }
        JToastHost(toast, Modifier.align(Alignment.TopCenter))
    }
}

@Composable
private fun ExportPagePreviewCard(page: ExportPageFile, revision: Int) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val pageLabel = stringResource(R.string.chat_export_page_label, page.pageNumber)
    var measuredWidthPx by remember { mutableIntStateOf(0) }
    var bitmap by remember(page.file.absolutePath, revision) { mutableStateOf<Bitmap?>(null) }

    LaunchedEffect(page.file.absolutePath, revision, measuredWidthPx) {
        if (measuredWidthPx <= 0) return@LaunchedEffect
        val decoded = ChatExportRenderer.decodeThumbnail(page.file, measuredWidthPx)
        bitmap = decoded
    }
    DisposableEffect(page.file.absolutePath, revision) {
        onDispose {
            bitmap?.let { if (!it.isRecycled) it.recycle() }
            bitmap = null
        }
    }

    val aspect = if (page.heightPx > 0) {
        (page.widthPx.toFloat() / page.heightPx.toFloat()).coerceIn(0.05f, 4f)
    } else 1f

    Column(
        Modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        if (page.totalPages > 1) {
            Text(
                text = stringResource(R.string.chat_export_page_of, page.pageNumber, page.totalPages),
                style = type.caption,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.testTag("export-page-heading-${page.pageNumber}"),
            )
        }
        val shape = RoundedCornerShape(Tokens.Radius.card)
        Box(
            Modifier
                .fillMaxWidth()
                .aspectRatio(aspect)
                .clip(shape)
                .background(palette.surface)
                .border(Tokens.Size.hairline, palette.line, shape)
                .onSizeChanged { if (it.width > 0) measuredWidthPx = it.width }
                .testTag(if (bitmap != null) "export-page-ready-${page.pageNumber}" else "export-page-loading-${page.pageNumber}")
                .semantics {
                    contentDescription = pageLabel
                    role = Role.Image
                },
            contentAlignment = Alignment.Center,
        ) {
            val previewBitmap = bitmap
            if (previewBitmap != null && !previewBitmap.isRecycled) {
                Image(
                    bitmap = previewBitmap.asImageBitmap(),
                    contentDescription = null,
                    contentScale = ContentScale.FillWidth,
                    modifier = Modifier.fillMaxSize().testTag("export-page-${page.pageNumber}"),
                )
            }
        }
    }
}
