package dev.mygo

import android.Manifest
import android.content.ContentResolver
import android.content.ContentUris
import android.content.Intent
import android.content.pm.PackageManager
import android.database.Cursor
import android.net.Uri
import android.provider.CalendarContract
import android.provider.ContactsContract
import android.provider.Settings
import org.json.JSONArray
import org.json.JSONObject

class AndroidPIMPlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "status" -> reply.success(permissionStatus())
            "requestPermissions" -> {
                val wantContacts = args.optBoolean("contacts", false)
                val wantCalendars = args.optBoolean("calendars", false)
                val perms = ArrayList<String>()
                if (wantContacts) perms.add(Manifest.permission.READ_CONTACTS)
                if (wantCalendars) perms.add(Manifest.permission.READ_CALENDAR)
                if (perms.isEmpty()) {
                    reply.success(permissionStatus())
                    return
                }
                PluginHost.requestPermissions(perms.toTypedArray()) {
                    reply.success(permissionStatus())
                }
            }
            "listCalendarsAndEvents" -> {
                if (!hasPermission(Manifest.permission.READ_CALENDAR)) {
                    reply.failure(PluginFailure("PermissionDenied", "READ_CALENDAR permission not granted"))
                    return
                }
                val startMs = args.optLong("startMs", 0L)
                val endMs = args.optLong("endMs", 0L)
                if (endMs <= startMs) {
                    reply.failure(PluginFailure("InvalidArgument", "endMs must be greater than startMs"))
                    return
                }
                Thread({
                    try {
                        reply.success(queryCalendarsAndEvents(startMs, endMs))
                    } catch (e: SecurityException) {
                        reply.failure(PluginFailure("PermissionDenied", e.message ?: "READ_CALENDAR denied"))
                    } catch (e: Exception) {
                        reply.failure(PluginFailure("QueryFailed", e.message ?: e.javaClass.simpleName))
                    }
                }, "mailcove-android-cal").start()
            }
            "listContacts" -> {
                if (!hasPermission(Manifest.permission.READ_CONTACTS)) {
                    reply.failure(PluginFailure("PermissionDenied", "READ_CONTACTS permission not granted"))
                    return
                }
                Thread({
                    try {
                        reply.success(queryContacts())
                    } catch (e: SecurityException) {
                        reply.failure(PluginFailure("PermissionDenied", e.message ?: "READ_CONTACTS denied"))
                    } catch (e: Exception) {
                        reply.failure(PluginFailure("QueryFailed", e.message ?: e.javaClass.simpleName))
                    }
                }, "mailcove-android-contacts").start()
            }
            "openSettings" -> {
                try {
                    val ctx = PluginHost.context
                    ctx.startActivity(
                        Intent(
                            Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                            Uri.fromParts("package", ctx.packageName, null),
                        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    )
                    reply.success(JSONObject())
                } catch (e: Exception) {
                    reply.failure(PluginFailure("OpenFailed", e.message ?: e.javaClass.simpleName))
                }
            }
            else -> reply.failure(PluginFailure("UnknownMethod", method))
        }
    }

    private fun hasPermission(perm: String): Boolean {
        return PluginHost.context.checkSelfPermission(perm) == PackageManager.PERMISSION_GRANTED
    }

    private fun permissionStatus(): JSONObject {
        return JSONObject()
            .put("contacts", hasPermission(Manifest.permission.READ_CONTACTS))
            .put("calendars", hasPermission(Manifest.permission.READ_CALENDAR))
    }

    private fun queryCalendarsAndEvents(startMs: Long, endMs: Long): JSONObject {
        val resolver = PluginHost.context.contentResolver
        val calendarsArr = JSONArray()
        val visibleCalIds = HashSet<String>()

        val calProjection = arrayOf(
            CalendarContract.Calendars._ID,
            CalendarContract.Calendars.CALENDAR_DISPLAY_NAME,
            CalendarContract.Calendars.ACCOUNT_NAME,
            CalendarContract.Calendars.CALENDAR_COLOR,
            CalendarContract.Calendars.VISIBLE,
        )
        query(
            resolver,
            CalendarContract.Calendars.CONTENT_URI,
            calProjection,
            null,
            null,
            "${CalendarContract.Calendars.CALENDAR_DISPLAY_NAME} ASC",
        ).use { c ->
            val idIdx = c.getColumnIndex(CalendarContract.Calendars._ID)
            val nameIdx = c.getColumnIndex(CalendarContract.Calendars.CALENDAR_DISPLAY_NAME)
            val acctIdx = c.getColumnIndex(CalendarContract.Calendars.ACCOUNT_NAME)
            val colorIdx = c.getColumnIndex(CalendarContract.Calendars.CALENDAR_COLOR)
            val visIdx = c.getColumnIndex(CalendarContract.Calendars.VISIBLE)
            while (c.moveToNext()) {
                val visible = getInt(c, visIdx, 1) != 0
                if (!visible) continue
                val id = getString(c, idIdx)
                if (id.isEmpty()) continue
                val displayName = getString(c, nameIdx).trim()
                val accountName = getString(c, acctIdx).trim()
                val name = when {
                    displayName.isNotEmpty() -> displayName
                    accountName.isNotEmpty() -> accountName
                    else -> "Android Calendar $id"
                }
                val colorHex = if (colorIdx >= 0 && !c.isNull(colorIdx)) {
                    String.format("#%06x", c.getInt(colorIdx) and 0xFFFFFF)
                } else {
                    "#7aa2f7"
                }
                visibleCalIds.add(id)
                calendarsArr.put(
                    JSONObject()
                        .put("id", id)
                        .put("name", name)
                        .put("accountName", accountName)
                        .put("color", colorHex)
                )
            }
        }

        val eventsArr = JSONArray()
        if (visibleCalIds.isNotEmpty()) {
            val builder = CalendarContract.Instances.CONTENT_URI.buildUpon()
            ContentUris.appendId(builder, startMs)
            ContentUris.appendId(builder, endMs)
            val evProjection = arrayOf(
                CalendarContract.Instances.EVENT_ID,
                CalendarContract.Instances.CALENDAR_ID,
                CalendarContract.Instances.TITLE,
                CalendarContract.Instances.BEGIN,
                CalendarContract.Instances.END,
                CalendarContract.Instances.ALL_DAY,
                CalendarContract.Instances.EVENT_LOCATION,
                CalendarContract.Instances.DESCRIPTION,
                CalendarContract.Instances.EVENT_TIMEZONE,
                CalendarContract.Instances.STATUS,
                CalendarContract.Instances.SELF_ATTENDEE_STATUS,
                CalendarContract.Instances.RRULE,
                CalendarContract.Instances.ORGANIZER,
            )
            val maxEvents = 10000
            query(
                resolver,
                builder.build(),
                evProjection,
                null,
                null,
                "${CalendarContract.Instances.BEGIN} ASC",
            ).use { c ->
                val evIdIdx = c.getColumnIndex(CalendarContract.Instances.EVENT_ID)
                val calIdIdx = c.getColumnIndex(CalendarContract.Instances.CALENDAR_ID)
                val titleIdx = c.getColumnIndex(CalendarContract.Instances.TITLE)
                val beginIdx = c.getColumnIndex(CalendarContract.Instances.BEGIN)
                val endIdx = c.getColumnIndex(CalendarContract.Instances.END)
                val allDayIdx = c.getColumnIndex(CalendarContract.Instances.ALL_DAY)
                val locIdx = c.getColumnIndex(CalendarContract.Instances.EVENT_LOCATION)
                val descIdx = c.getColumnIndex(CalendarContract.Instances.DESCRIPTION)
                val tzIdx = c.getColumnIndex(CalendarContract.Instances.EVENT_TIMEZONE)
                val statusIdx = c.getColumnIndex(CalendarContract.Instances.STATUS)
                val selfIdx = c.getColumnIndex(CalendarContract.Instances.SELF_ATTENDEE_STATUS)
                val rruleIdx = c.getColumnIndex(CalendarContract.Instances.RRULE)
                val orgIdx = c.getColumnIndex(CalendarContract.Instances.ORGANIZER)

                while (c.moveToNext() && eventsArr.length() < maxEvents) {
                    val calId = getString(c, calIdIdx)
                    if (!visibleCalIds.contains(calId)) continue
                    val statusCode = getInt(c, statusIdx, CalendarContract.Events.STATUS_CONFIRMED)
                    if (statusCode == CalendarContract.Events.STATUS_CANCELED) continue

                    val evId = getString(c, evIdIdx)
                    val begin = getLong(c, beginIdx, 0L)
                    val end = getLong(c, endIdx, begin)
                    if (evId.isEmpty() || begin <= 0L) continue

                    val status = when (statusCode) {
                        CalendarContract.Events.STATUS_TENTATIVE -> "tentative"
                        else -> "confirmed"
                    }
                    val selfResponse = when (getInt(c, selfIdx, CalendarContract.Attendees.ATTENDEE_STATUS_NONE)) {
                        CalendarContract.Attendees.ATTENDEE_STATUS_ACCEPTED -> "accepted"
                        CalendarContract.Attendees.ATTENDEE_STATUS_DECLINED -> "declined"
                        CalendarContract.Attendees.ATTENDEE_STATUS_TENTATIVE -> "tentative"
                        CalendarContract.Attendees.ATTENDEE_STATUS_INVITED -> "needsAction"
                        else -> ""
                    }
                    eventsArr.put(
                        JSONObject()
                            .put("eventId", evId)
                            .put("calendarId", calId)
                            .put("title", getString(c, titleIdx).trim())
                            .put("startMs", begin)
                            .put("endMs", end)
                            .put("allDay", getInt(c, allDayIdx, 0) != 0)
                            .put("location", getString(c, locIdx).trim())
                            .put("description", getString(c, descIdx).trim())
                            .put("timezone", getString(c, tzIdx).trim())
                            .put("status", status)
                            .put("selfResponse", selfResponse)
                            .put("recurring", getString(c, rruleIdx).isNotEmpty())
                            .put("organizer", getString(c, orgIdx).trim())
                    )
                }
            }
        }

        return JSONObject()
            .put("calendars", calendarsArr)
            .put("events", eventsArr)
    }

    private class ContactAcc(val id: String, var displayName: String) {
        var firstName: String = ""
        var lastName: String = ""
        var email: String = ""
        var secondEmail: String = ""
        var phone: String = ""
        var mobile: String = ""
        var company: String = ""
        var jobTitle: String = ""
        var website: String = ""
        var address: String = ""
        var notes: String = ""
    }

    private fun queryContacts(): JSONObject {
        val resolver = PluginHost.context.contentResolver
        val byId = LinkedHashMap<String, ContactAcc>()
        val maxContacts = 10000

        query(
            resolver,
            ContactsContract.Contacts.CONTENT_URI,
            arrayOf(
                ContactsContract.Contacts._ID,
                ContactsContract.Contacts.DISPLAY_NAME_PRIMARY,
            ),
            null,
            null,
            "${ContactsContract.Contacts.DISPLAY_NAME_PRIMARY} ASC",
        ).use { c ->
            val idIdx = c.getColumnIndex(ContactsContract.Contacts._ID)
            val nameIdx = c.getColumnIndex(ContactsContract.Contacts.DISPLAY_NAME_PRIMARY)
            while (c.moveToNext() && byId.size < maxContacts) {
                val id = getString(c, idIdx)
                if (id.isEmpty()) continue
                byId[id] = ContactAcc(id, getString(c, nameIdx).trim())
            }
        }

        if (byId.isNotEmpty()) {
            val mimeTypes = arrayOf(
                ContactsContract.CommonDataKinds.StructuredName.CONTENT_ITEM_TYPE,
                ContactsContract.CommonDataKinds.Email.CONTENT_ITEM_TYPE,
                ContactsContract.CommonDataKinds.Phone.CONTENT_ITEM_TYPE,
                ContactsContract.CommonDataKinds.Organization.CONTENT_ITEM_TYPE,
                ContactsContract.CommonDataKinds.Website.CONTENT_ITEM_TYPE,
                ContactsContract.CommonDataKinds.StructuredPostal.CONTENT_ITEM_TYPE,
                ContactsContract.CommonDataKinds.Note.CONTENT_ITEM_TYPE,
            )
            val placeholders = mimeTypes.joinToString(",") { "?" }
            query(
                resolver,
                ContactsContract.Data.CONTENT_URI,
                arrayOf(
                    ContactsContract.Data.CONTACT_ID,
                    ContactsContract.Data.MIMETYPE,
                    ContactsContract.Data.DATA1,
                    ContactsContract.Data.DATA2,
                    ContactsContract.Data.DATA3,
                    ContactsContract.Data.DATA4,
                ),
                "${ContactsContract.Data.MIMETYPE} IN ($placeholders)",
                mimeTypes,
                null,
            ).use { c ->
                val idIdx = c.getColumnIndex(ContactsContract.Data.CONTACT_ID)
                val mimeIdx = c.getColumnIndex(ContactsContract.Data.MIMETYPE)
                val d1Idx = c.getColumnIndex(ContactsContract.Data.DATA1)
                val d2Idx = c.getColumnIndex(ContactsContract.Data.DATA2)
                val d3Idx = c.getColumnIndex(ContactsContract.Data.DATA3)
                val d4Idx = c.getColumnIndex(ContactsContract.Data.DATA4)

                while (c.moveToNext()) {
                    val acc = byId[getString(c, idIdx)] ?: continue
                    val mime = getString(c, mimeIdx)
                    val d1 = getString(c, d1Idx).trim()
                    val d2 = getString(c, d2Idx).trim()
                    val d3 = getString(c, d3Idx).trim()
                    val d4 = getString(c, d4Idx).trim()

                    when (mime) {
                        ContactsContract.CommonDataKinds.StructuredName.CONTENT_ITEM_TYPE -> {
                            if (acc.firstName.isEmpty() && d2.isNotEmpty()) acc.firstName = d2
                            if (acc.lastName.isEmpty() && d3.isNotEmpty()) acc.lastName = d3
                        }
                        ContactsContract.CommonDataKinds.Email.CONTENT_ITEM_TYPE -> {
                            if (d1.isNotEmpty()) {
                                if (acc.email.isEmpty()) {
                                    acc.email = d1
                                } else if (acc.secondEmail.isEmpty() && !acc.email.equals(d1, ignoreCase = true)) {
                                    acc.secondEmail = d1
                                }
                            }
                        }
                        ContactsContract.CommonDataKinds.Phone.CONTENT_ITEM_TYPE -> {
                            if (d1.isNotEmpty()) {
                                val phoneType = getInt(c, d2Idx, ContactsContract.CommonDataKinds.Phone.TYPE_OTHER)
                                if (phoneType == ContactsContract.CommonDataKinds.Phone.TYPE_MOBILE) {
                                    if (acc.mobile.isEmpty()) acc.mobile = d1
                                    else if (acc.phone.isEmpty() && acc.mobile != d1) acc.phone = d1
                                } else {
                                    if (acc.phone.isEmpty()) acc.phone = d1
                                    else if (acc.mobile.isEmpty() && acc.phone != d1) acc.mobile = d1
                                }
                            }
                        }
                        ContactsContract.CommonDataKinds.Organization.CONTENT_ITEM_TYPE -> {
                            if (acc.company.isEmpty() && d1.isNotEmpty()) acc.company = d1
                            if (acc.jobTitle.isEmpty() && d4.isNotEmpty()) acc.jobTitle = d4
                        }
                        ContactsContract.CommonDataKinds.Website.CONTENT_ITEM_TYPE -> {
                            if (acc.website.isEmpty() && d1.isNotEmpty()) acc.website = d1
                        }
                        ContactsContract.CommonDataKinds.StructuredPostal.CONTENT_ITEM_TYPE -> {
                            if (acc.address.isEmpty() && d1.isNotEmpty()) {
                                acc.address = d1.replace("\n", ", ")
                            }
                        }
                        ContactsContract.CommonDataKinds.Note.CONTENT_ITEM_TYPE -> {
                            if (acc.notes.isEmpty() && d1.isNotEmpty()) acc.notes = d1
                        }
                    }
                }
            }
        }

        val out = JSONArray()
        for (acc in byId.values) {
            if (acc.displayName.isEmpty() && acc.email.isEmpty() && acc.phone.isEmpty() && acc.mobile.isEmpty()) {
                continue
            }
            out.put(
                JSONObject()
                    .put("id", acc.id)
                    .put("displayName", acc.displayName)
                    .put("firstName", acc.firstName)
                    .put("lastName", acc.lastName)
                    .put("email", acc.email)
                    .put("secondEmail", acc.secondEmail)
                    .put("phone", acc.phone)
                    .put("mobile", acc.mobile)
                    .put("company", acc.company)
                    .put("jobTitle", acc.jobTitle)
                    .put("website", acc.website)
                    .put("address", acc.address)
                    .put("notes", acc.notes)
            )
        }
        return JSONObject().put("contacts", out)
    }

    // A provider that is gone or crashed answers null. That is an error, not an empty calendar or
    // address book, which would remove everything MailCove knows.
    private fun query(
        resolver: ContentResolver,
        uri: Uri,
        columns: Array<String>,
        where: String?,
        args: Array<String>?,
        order: String?,
    ): Cursor = resolver.query(uri, columns, where, args, order)
        ?: throw IllegalStateException("no answer from ${uri.authority}")

    private fun getString(c: Cursor, idx: Int): String {
        if (idx < 0 || c.isNull(idx)) return ""
        return c.getString(idx) ?: ""
    }

    private fun getInt(c: Cursor, idx: Int, fallback: Int): Int {
        if (idx < 0 || c.isNull(idx)) return fallback
        return c.getInt(idx)
    }

    private fun getLong(c: Cursor, idx: Int, fallback: Long): Long {
        if (idx < 0 || c.isNull(idx)) return fallback
        return c.getLong(idx)
    }
}
