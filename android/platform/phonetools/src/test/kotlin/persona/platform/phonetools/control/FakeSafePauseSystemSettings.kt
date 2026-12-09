package persona.platform.phonetools.control

/** In-memory system settings for safe pause tests; [writable] is whether Persona holds WRITE_SECURE_SETTINGS. */
class FakeSafePauseSystemSettings(
    var writable: Boolean = true,
    val secure: MutableMap<String, String> = mutableMapOf(),
    val global: MutableMap<String, Int> = mutableMapOf(),
) : SafePauseSystemSettings {
    val writes = mutableListOf<String>()
    /** Keys the platform refuses to change even with the permission. */
    val locked = mutableSetOf<String>()

    override fun canWrite() = writable
    override fun secureString(key: String) = secure[key]
    override fun secureInt(key: String) = secure[key]?.toIntOrNull() ?: 0
    override fun globalInt(key: String) = global[key] ?: 0

    override fun putSecureString(key: String, value: String): Boolean = write(key) { secure[key] = value }
    override fun putSecureInt(key: String, value: Int): Boolean = write(key) { secure[key] = value.toString() }
    override fun putGlobalInt(key: String, value: Int): Boolean = write(key) { global[key] = value }

    private fun write(key: String, apply: () -> Unit): Boolean {
        if (!writable) throw SecurityException("WRITE_SECURE_SETTINGS")
        writes += key
        if (key in locked) return false
        apply()
        return true
    }
}
