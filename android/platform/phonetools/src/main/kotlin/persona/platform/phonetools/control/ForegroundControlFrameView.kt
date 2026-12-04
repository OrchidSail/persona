package persona.platform.phonetools.control

import android.animation.ValueAnimator
import android.content.Context
import android.graphics.Canvas
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.Shader
import android.view.View
import android.view.animation.AccelerateDecelerateInterpolator
import androidx.core.content.ContextCompat
import androidx.core.graphics.ColorUtils
import persona.platform.phonetools.R
import kotlin.math.roundToInt

internal enum class ForegroundFrameVisualState {
    RUNNING,
    PAUSED,
    ATTENTION,
}

/**
 * Fullscreen non-blocking breathing edge-glow frame mounted ONLY during active foreground
 * main-screen control (`isActive && !usingVirtualDisplayMode`).
 *
 * - Center area is 100% transparent (pure [Paint.Style.STROKE] around the display perimeter).
 * - Non-touchable, non-focusable, and hidden from accessibility (`IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS`)
 *   so it never intercepts touches, IME, injected gestures, or UI tree collection.
 * - Adapts border gradient and breathing cadence across running (blue-cyan), paused (soft amber),
 *   and pending-attention (vivid amber-orange) states.
 */
internal class ForegroundControlFrameView(
    context: Context,
) : View(context) {

    private val strokeWidthPx: Float =
        context.resources.getDimension(R.dimen.phonetools_overlay_fg_frame_stroke_width)
    private val glowWidthPx: Float =
        context.resources.getDimension(R.dimen.phonetools_overlay_fg_frame_glow_width)
    private val cornerRadiusPx: Float =
        context.resources.getDimension(R.dimen.phonetools_overlay_fg_frame_corner_radius)

    private val borderPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = strokeWidthPx
    }
    private val outerGlowPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = glowWidthPx
    }
    private val innerGlowPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = glowWidthPx * 0.55f
    }

    private val borderRect = RectF()
    private val outerGlowRect = RectF()
    private val innerGlowRect = RectF()

    private var visualState: ForegroundFrameVisualState = ForegroundFrameVisualState.RUNNING
    private var startColor: Int = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_running_start)
    private var endColor: Int = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_running_end)
    private var glowColor: Int = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_running_glow)

    private var breathFactor: Float = 0.85f
    private var breathAnimator: ValueAnimator? = null
    private var breathingDesired: Boolean = false

    val currentVisualState: ForegroundFrameVisualState
        get() = visualState

    val activeStartColor: Int
        get() = startColor

    val activeEndColor: Int
        get() = endColor

    val isBreathing: Boolean
        get() = breathAnimator != null

    init {
        isClickable = false
        isFocusable = false
        isFocusableInTouchMode = false
        background = null
        importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
        setWillNotDraw(false)
        applyPalette(ForegroundFrameVisualState.RUNNING)
    }

    fun setVisualState(state: ForegroundFrameVisualState) {
        val changed = visualState != state
        visualState = state
        applyPalette(state)
        rebuildShaders(width, height)
        if (changed && breathingDesired && visibility == VISIBLE) {
            restartBreathingAnimator()
        }
        invalidate()
    }

    fun startBreathing() {
        breathingDesired = true
        if (visibility != VISIBLE) return
        if (breathAnimator != null) return
        restartBreathingAnimator()
    }

    fun stopBreathing() {
        breathingDesired = false
        cancelAnimatorOnly()
    }

    override fun setVisibility(visibility: Int) {
        val previous = this.visibility
        super.setVisibility(visibility)
        if (previous == visibility) return
        if (visibility == VISIBLE) {
            if (breathingDesired && breathAnimator == null) {
                restartBreathingAnimator()
            }
        } else {
            cancelAnimatorOnly()
        }
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        if (w <= 0 || h <= 0) return
        val halfBorder = strokeWidthPx / 2f
        borderRect.set(halfBorder, halfBorder, w - halfBorder, h - halfBorder)

        val halfOuterGlow = glowWidthPx / 2f
        outerGlowRect.set(halfOuterGlow, halfOuterGlow, w - halfOuterGlow, h - halfOuterGlow)

        val innerInset = strokeWidthPx * 0.85f + innerGlowPaint.strokeWidth / 2f
        innerGlowRect.set(innerInset, innerInset, w - innerInset, h - innerInset)

        rebuildShaders(w, h)
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        if (width <= 0 || height <= 0) return

        val outerGlowAlpha = (OUTER_GLOW_MAX_ALPHA * breathFactor).roundToInt().coerceIn(0, 255)
        outerGlowPaint.alpha = outerGlowAlpha
        canvas.drawRoundRect(outerGlowRect, cornerRadiusPx, cornerRadiusPx, outerGlowPaint)

        val innerGlowAlpha = (INNER_GLOW_MAX_ALPHA * breathFactor).roundToInt().coerceIn(0, 255)
        innerGlowPaint.alpha = innerGlowAlpha
        val innerCorner = (cornerRadiusPx - strokeWidthPx * 0.5f).coerceAtLeast(0f)
        canvas.drawRoundRect(innerGlowRect, innerCorner, innerCorner, innerGlowPaint)

        borderPaint.alpha = (255f * breathFactor).roundToInt().coerceIn(0, 255)
        canvas.drawRoundRect(borderRect, cornerRadiusPx, cornerRadiusPx, borderPaint)
    }

    override fun onDetachedFromWindow() {
        cancelAnimatorOnly()
        super.onDetachedFromWindow()
    }

    private fun applyPalette(state: ForegroundFrameVisualState) {
        when (state) {
            ForegroundFrameVisualState.RUNNING -> {
                startColor = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_running_start)
                endColor = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_running_end)
                glowColor = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_running_glow)
            }
            ForegroundFrameVisualState.PAUSED -> {
                startColor = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_paused_start)
                endColor = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_paused_end)
                glowColor = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_paused_glow)
            }
            ForegroundFrameVisualState.ATTENTION -> {
                startColor = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_attention_start)
                endColor = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_attention_end)
                glowColor = ContextCompat.getColor(context, R.color.phonetools_overlay_fg_frame_attention_glow)
            }
        }
        outerGlowPaint.color = ColorUtils.setAlphaComponent(glowColor, OUTER_GLOW_MAX_ALPHA)
        innerGlowPaint.color = ColorUtils.setAlphaComponent(glowColor, INNER_GLOW_MAX_ALPHA)
    }

    private fun rebuildShaders(w: Int, h: Int) {
        if (w <= 0 || h <= 0) {
            borderPaint.color = startColor
            borderPaint.shader = null
            return
        }
        borderPaint.shader = LinearGradient(
            0f,
            0f,
            w.toFloat(),
            h.toFloat(),
            intArrayOf(startColor, endColor, startColor),
            floatArrayOf(0f, 0.5f, 1f),
            Shader.TileMode.CLAMP,
        )
    }

    private fun restartBreathingAnimator() {
        cancelAnimatorOnly()
        val (minAlpha, maxAlpha, durationMs) = when (visualState) {
            ForegroundFrameVisualState.RUNNING -> Triple(0.50f, 1.0f, RUNNING_BREATH_DURATION_MS)
            ForegroundFrameVisualState.PAUSED -> Triple(0.38f, 0.85f, PAUSED_BREATH_DURATION_MS)
            ForegroundFrameVisualState.ATTENTION -> Triple(0.42f, 1.0f, ATTENTION_BREATH_DURATION_MS)
        }
        breathFactor = minAlpha
        breathAnimator = ValueAnimator.ofFloat(minAlpha, maxAlpha).apply {
            duration = durationMs
            repeatMode = ValueAnimator.REVERSE
            repeatCount = ValueAnimator.INFINITE
            interpolator = AccelerateDecelerateInterpolator()
            addUpdateListener { anim ->
                breathFactor = anim.animatedValue as Float
                invalidate()
            }
            start()
        }
    }

    private fun cancelAnimatorOnly() {
        breathAnimator?.cancel()
        breathAnimator = null
    }

    private companion object {
        const val OUTER_GLOW_MAX_ALPHA = 76
        const val INNER_GLOW_MAX_ALPHA = 42
        const val RUNNING_BREATH_DURATION_MS = 1_800L
        const val PAUSED_BREATH_DURATION_MS = 2_200L
        const val ATTENTION_BREATH_DURATION_MS = 1_100L
    }
}
