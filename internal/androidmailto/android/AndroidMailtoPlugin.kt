package dev.mygo

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import org.json.JSONObject

/** Only there because the build wants a plugin class; the work is done by MailtoActivity. */
class AndroidMailtoPlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        reply.failure(PluginFailure("UnknownMethod", method))
    }
}

/**
 * Receives email links from other apps (ACTION_SENDTO and ACTION_VIEW with mailto:) and opens them in
 * the app's own activity as a link. That one only knows ACTION_VIEW, and the extras of SENDTO, which
 * many apps use for the subject and text, have to go into the link. Attachments are not taken over.
 */
class MailtoActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        try {
            mailtoLink(intent)?.let { link ->
                startActivity(
                    Intent(this, MyGoActivity::class.java)
                        .setAction(Intent.ACTION_VIEW)
                        .setData(link)
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                )
            }
        } catch (e: RuntimeException) {
            // What another app sent must not take the app down: extras that cannot be read, or too much.
            android.util.Log.w("MailCove", "email link not opened: ${e.javaClass.simpleName}")
        }
        finish()
    }

    private fun mailtoLink(intent: Intent?): Uri? {
        val data = intent?.data ?: return null
        if (!"mailto".equals(data.scheme, ignoreCase = true)) return null
        val given = data.toString().replace("#", "%23") // no fragment: what follows would be lost in it
        val link = StringBuilder(given)
        val query = given.substringAfter('?', "").split('&').map { it.substringBefore('=').lowercase() }
        fun add(key: String, value: CharSequence?, max: Int = MAX_FIELD) {
            if (value.isNullOrEmpty() || key in query) return // the link itself comes first
            link.append(if (link.contains('?')) '&' else '?')
            link.append(key).append('=').append(Uri.encode(value.toString().take(max)))
        }
        if (data.schemeSpecificPart.substringBefore('?').isBlank()) {
            add("to", intent.getStringArrayExtra(Intent.EXTRA_EMAIL)?.joinToString(","))
        }
        add("cc", intent.getStringArrayExtra(Intent.EXTRA_CC)?.joinToString(","))
        add("bcc", intent.getStringArrayExtra(Intent.EXTRA_BCC)?.joinToString(","))
        add("subject", intent.getStringExtra(Intent.EXTRA_SUBJECT))
        add("body", intent.getCharSequenceExtra(Intent.EXTRA_TEXT), MAX_TEXT)
        return Uri.parse(link.toString())
    }

    private companion object {
        // Characters; encoded each can take nine, and Android passes on less than 1 MB.
        const val MAX_FIELD = 2_000
        const val MAX_TEXT = 25_000
    }
}
