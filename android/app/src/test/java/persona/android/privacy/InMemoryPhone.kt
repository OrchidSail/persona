package persona.android.privacy

import persona.platform.phonetools.control.SafePauseSystemSettings

/** A phone's system settings in memory; [writable] is whether Persona holds WRITE_SECURE_SETTINGS. */
internal class InMemoryPhone(
    var writable: Boolean = true,
    val secure: MutableMap<String, String> = mutableMapOf(),
    val global: MutableMap<String, Int> = mutableMapOf(),
) : SafePauseSystemSettings {
    override fun canWrite() = writable
    override fun secureString(key: String) = secure[key]
    override fun secureInt(key: String) = secure[key]?.toIntOrNull() ?: 0
    override fun globalInt(key: String) = global[key] ?: 0
    override fun putSecureString(key: String, value: String) = write { secure[key] = value }
    override fun putSecureInt(key: String, value: Int) = write { secure[key] = value.toString() }
    override fun putGlobalInt(key: String, value: Int) = write(key) { global[key] = value }

    /** Keys the platform refuses to change even with the permission. */
    val locked = mutableSetOf<String>()

    private fun write(key: String = "", apply: () -> Unit): Boolean {
        if (!writable) throw SecurityException("WRITE_SECURE_SETTINGS")
        if (key in locked) return false
        apply()
        return true
    }
}
