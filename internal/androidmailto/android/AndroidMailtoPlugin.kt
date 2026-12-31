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
        val link = try {
            mailtoLink(intent)
        } catch (e: RuntimeException) { // extras of another app that cannot be read
            intent?.data?.takeIf { "mailto".equals(it.scheme, ignoreCase = true) }
        }
        if (link != null) {
            startActivity(
                Intent(this, MyGoActivity::class.java)
                    .setAction(Intent.ACTION_VIEW)
                    .setData(link)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            )
        }
        finish()
    }

    private fun mailtoLink(intent: Intent?): Uri? {
        val data = intent?.data ?: return null
        if (!"mailto".equals(data.scheme, ignoreCase = true)) return null
        val link = StringBuilder(data.toString())
        val query = data.toString().substringAfter('?', "").split('&').map { it.substringBefore('=').lowercase() }
        fun add(key: String, value: CharSequence?) {
            if (value.isNullOrEmpty() || key in query) return // the link itself comes first
            link.append(if (link.contains('?')) '&' else '?')
            link.append(key).append('=').append(Uri.encode(value.toString().take(MAX_EXTRA)))
        }
        if (data.schemeSpecificPart.substringBefore('?').isBlank()) {
            add("to", intent.getStringArrayExtra(Intent.EXTRA_EMAIL)?.joinToString(","))
        }
        add("cc", intent.getStringArrayExtra(Intent.EXTRA_CC)?.joinToString(","))
        add("bcc", intent.getStringArrayExtra(Intent.EXTRA_BCC)?.joinToString(","))
        add("subject", intent.getStringExtra(Intent.EXTRA_SUBJECT))
        add("body", intent.getCharSequenceExtra(Intent.EXTRA_TEXT))
        return Uri.parse(link.toString())
    }

    private companion object {
        const val MAX_EXTRA = 100_000
    }
}
