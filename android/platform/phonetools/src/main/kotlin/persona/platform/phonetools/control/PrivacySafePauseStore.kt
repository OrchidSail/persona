package persona.platform.phonetools.control

import android.accessibilityservice.AccessibilityServiceInfo
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.provider.Settings
import android.view.accessibility.AccessibilityManager
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.util.concurrent.CopyOnWriteArrayList

/**
 * Process-wide persistent store for Banking Safe Pause.
 *
 * Persists `paused` and `paused_at_ms` in SharedPreferences so cold starts, package-update
 * broadcasts, and background services strictly suppress accessibility auto-recovery and overlays
 * while the user is paused for banking.
 */
object PrivacySafePauseStore {
    private const val PREFS_NAME = "privacy-safe-pause"
    private const val KEY_PAUSED = "paused"
    private const val KEY_PAUSED_AT_MS = "paused_at_ms"

    private val _paused = MutableStateFlow(false)
    val paused: StateFlow<Boolean> = _paused.asStateFlow()

    private val _pausedAtMillis = MutableStateFlow(0L)
    val pausedAtMillis: StateFlow<Long> = _pausedAtMillis.asStateFlow()

    private val listeners = CopyOnWriteArrayList<() -> Unit>()

    private fun prefs(context: Context) =
        context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    fun initialize(context: Context) {
        val p = prefs(context)
        _paused.value = p.getBoolean(KEY_PAUSED, false)
        _pausedAtMillis.value = p.getLong(KEY_PAUSED_AT_MS, 0L)
    }

    fun isPaused(context: Context): Boolean {
        val value = prefs(context).getBoolean(KEY_PAUSED, false)
        if (_paused.value != value) {
            _paused.value = value
        }
        return value
    }

    fun pausedAtMillis(context: Context): Long {
        val value = prefs(context).getLong(KEY_PAUSED_AT_MS, 0L)
        if (_pausedAtMillis.value != value) {
            _pausedAtMillis.value = value
        }
        return value
    }

    fun setPaused(
        context: Context,
        paused: Boolean,
        nowMillis: Long = System.currentTimeMillis(),
    ) {
        val timestamp = if (paused) nowMillis else 0L
        prefs(context).edit()
            .putBoolean(KEY_PAUSED, paused)
            .putLong(KEY_PAUSED_AT_MS, timestamp)
            .apply()
        _paused.value = paused
        _pausedAtMillis.value = timestamp
        notifyListeners()
    }

    /**
     * Called from AccessibilityService.onServiceConnected() when the user manually re-enables any
     * Persona accessibility service in system settings, preventing paused-state drift.
     */
    fun onAccessibilityServiceConnected(context: Context) {
        if (isPaused(context)) {
            setPaused(context, paused = false, nowMillis = 0L)
        } else {
            notifyListeners()
        }
    }

    fun registerListener(listener: () -> Unit) {
        if (!listeners.contains(listener)) {
            listeners.add(listener)
        }
    }

    fun unregisterListener(listener: () -> Unit) {
        listeners.remove(listener)
    }

    fun accessibilitySettingsIntent(): Intent =
        Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    /**
     * Checks live AccessibilityManager enabled services and Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES
     * (plus an optional live-bound flag) to determine whether [component] is currently enabled.
     */
    fun isAccessibilityServiceEnabled(
        context: Context,
        component: ComponentName,
        liveBound: Boolean = false,
    ): Boolean {
        if (liveBound) return true
        val am = runCatching {
            context.getSystemService(Context.ACCESSIBILITY_SERVICE) as? AccessibilityManager
        }.getOrNull()
        val enabledByManager = runCatching {
            am?.getEnabledAccessibilityServiceList(AccessibilityServiceInfo.FEEDBACK_ALL_MASK)
                ?.any { info ->
                    val byId = info.id?.let { ComponentName.unflattenFromString(it) } == component
                    val si = info.resolveInfo?.serviceInfo
                    val byResolve = si != null &&
                        si.packageName == component.packageName &&
                        si.name == component.className
                    byId || byResolve
                } == true
        }.getOrDefault(false)
        if (enabledByManager) return true

        val enabledSetting = runCatching {
            Settings.Secure.getString(
                context.contentResolver,
                Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
            ).orEmpty()
        }.getOrDefault("")
        return enabledSetting.split(':').any { entry ->
            entry.isNotBlank() && ComponentName.unflattenFromString(entry) == component
        }
    }

    private fun notifyListeners() {
        for (listener in listeners) {
            val _ = runCatching { listener() }
        }
    }

    fun resetForTest(context: Context? = null) {
        context?.let {
            prefs(it).edit().clear().apply()
        }
        _paused.value = false
        _pausedAtMillis.value = 0L
        listeners.clear()
    }
}
