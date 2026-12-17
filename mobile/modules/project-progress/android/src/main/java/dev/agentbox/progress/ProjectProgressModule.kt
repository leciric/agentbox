package dev.agentbox.progress

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import expo.modules.kotlin.records.Field
import expo.modules.kotlin.records.Record

// One quiet, ongoing notification per project while its agents work, with
// a progress bar: what expo-notifications can't post. The app updates it
// from each push about the project (features/notifications/progress.ts) and
// clears it once nothing is going on. They are grouped, under a summary
// while there are two or more.

class ProgressNotification : Record {
  @Field var tag: String = ""
  @Field var title: String = ""
  @Field var text: String = ""
  @Field var subText: String = ""
  @Field var done: Int = 0
  @Field var total: Int = 0
  @Field var url: String = ""
  @Field var channelName: String = "Project progress"
  @Field var channelDescription: String = ""
  @Field var summary: String = ""
}

private const val CHANNEL = "project-progress"
private const val GROUP = "dev.agentbox.progress"
private const val TAG_PREFIX = "agentbox-progress:"
private const val ID = 4711
private const val SUMMARY_TAG = "agentbox-progress-summary"
// A progress nobody updated for this long is stale: its last push was
// dropped (quiet hours, a kind the phone doesn't want), so it goes.
private const val TIMEOUT_MS = 2L * 60 * 60 * 1000

class ProjectProgressModule : Module() {
  private val context: Context
    get() = appContext.reactContext ?: throw IllegalStateException("no React context")

  override fun definition() = ModuleDefinition {
    Name("ProjectProgress")

    Function("show") { n: ProgressNotification ->
      val ctx = context
      ensureChannel(ctx, n.channelName, n.channelDescription)
      val manager = NotificationManagerCompat.from(ctx)
      if (!manager.areNotificationsEnabled()) return@Function
      val builder = NotificationCompat.Builder(ctx, CHANNEL)
        .setSmallIcon(smallIcon(ctx))
        .setContentTitle(n.title)
        .setContentText(n.text)
        .setStyle(NotificationCompat.BigTextStyle().bigText(n.text))
        .setOngoing(true)
        .setOnlyAlertOnce(true)
        .setSilent(true)
        .setShowWhen(false)
        .setCategory(NotificationCompat.CATEGORY_PROGRESS)
        .setPriority(NotificationCompat.PRIORITY_LOW)
        .setGroup(GROUP)
        .setTimeoutAfter(TIMEOUT_MS)
        .setContentIntent(open(ctx, n.url, n.tag.hashCode()))
      if (n.subText.isNotEmpty()) builder.setSubText(n.subText)
      if (n.total > 0) builder.setProgress(n.total, n.done.coerceIn(0, n.total), false)
      else builder.setProgress(0, 0, true)
      notify(manager, TAG_PREFIX + n.tag, builder)
      summarize(ctx, manager, n.summary)
    }

    Function("clear") { tag: String, summary: String ->
      val ctx = context
      val manager = NotificationManagerCompat.from(ctx)
      manager.cancel(TAG_PREFIX + tag, ID)
      summarize(ctx, manager, summary)
    }

    // The projects whose progress is shown now.
    Function("shown") {
      active(context).toList()
    }
  }

  private fun active(ctx: Context): Set<String> {
    val nm = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
    return nm.activeNotifications
      .mapNotNull { it.tag }
      .filter { it.startsWith(TAG_PREFIX) }
      .map { it.removePrefix(TAG_PREFIX) }
      .toSet()
  }

  // The group's summary, shown when two or more projects are in progress:
  // "2 projects in progress" folds them under one line.
  private fun summarize(ctx: Context, manager: NotificationManagerCompat, summary: String) {
    val n = active(ctx).size
    if (n < 2) {
      manager.cancel(SUMMARY_TAG, ID)
      return
    }
    val builder = NotificationCompat.Builder(ctx, CHANNEL)
      .setSmallIcon(smallIcon(ctx))
      .setContentTitle(summary)
      .setGroup(GROUP)
      .setGroupSummary(true)
      .setOngoing(true)
      .setOnlyAlertOnce(true)
      .setSilent(true)
      .setShowWhen(false)
      .setPriority(NotificationCompat.PRIORITY_LOW)
      .setContentIntent(open(ctx, "", 0))
    notify(manager, SUMMARY_TAG, builder)
  }

  private fun notify(manager: NotificationManagerCompat, tag: String, builder: NotificationCompat.Builder) {
    try {
      manager.notify(tag, ID, builder.build())
    } catch (e: SecurityException) {
      // POST_NOTIFICATIONS was taken back: nothing to show.
    }
  }

  private fun ensureChannel(ctx: Context, name: String, description: String) {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
    val nm = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
    // Created once, renamed when the app's language changes; its importance
    // is the user's from then on.
    val channel = nm.getNotificationChannel(CHANNEL)
      ?: NotificationChannel(CHANNEL, name, NotificationManager.IMPORTANCE_LOW).apply { setShowBadge(false) }
    channel.name = name
    channel.description = description
    nm.createNotificationChannel(channel)
  }

  // What a tap opens: the URL in this app, or the app as it was.
  private fun open(ctx: Context, url: String, code: Int): PendingIntent {
    val intent = if (url.isNotEmpty()) {
      Intent(Intent.ACTION_VIEW, Uri.parse(url)).setPackage(ctx.packageName)
    } else {
      ctx.packageManager.getLaunchIntentForPackage(ctx.packageName) ?: Intent()
    }
    intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
    return PendingIntent.getActivity(ctx, code, intent, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
  }

  // The icon expo-notifications uses: its notification_icon when the app
  // has one, else the app's.
  private fun smallIcon(ctx: Context): Int {
    val id = ctx.resources.getIdentifier("notification_icon", "drawable", ctx.packageName)
    return if (id != 0) id else ctx.applicationInfo.icon
  }
}
