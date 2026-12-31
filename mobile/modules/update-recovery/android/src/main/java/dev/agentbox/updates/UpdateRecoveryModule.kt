package dev.agentbox.updates

import android.content.ContentValues
import android.content.pm.PackageManager
import android.database.sqlite.SQLiteDatabase
import expo.modules.kotlin.exception.Exceptions
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import java.nio.ByteBuffer
import java.util.UUID

// expo-updates counts an update as good once it has drawn anything, and
// keeps launching it however it crashes after that. This writes in its
// database what it writes itself about one that crashed before: no good
// launch and a failed one. From then on it launches the newest of the others,
// down to the one in the APK, and doesn't take this one again
// (UpdateDao.loadLaunchableUpdatesForScope, CheckForUpdateProcedure).
//
// The table is expo-updates' own (UpdateEntity.kt). When a new version of it
// changes the names, this throws, and the app shows its "stopped" screen
// instead of leaving the update (connection/boot.ts).
class UpdateRecoveryModule : Module() {
  override fun definition() = ModuleDefinition {
    Name("UpdateRecovery")

    // How this build was distributed, "store" or "sideload", which
    // plugins/distribution.js wrote in its manifest.
    Constant("distribution") {
      val context = appContext.reactContext ?: throw Exceptions.ReactContextLost()
      context.packageManager.getApplicationInfo(context.packageName, PackageManager.GET_META_DATA).metaData?.getString("dev.agentbox.distribution")
    }

    AsyncFunction("markFailed") { id: String ->
      val context = appContext.reactContext ?: throw Exceptions.ReactContextLost()
      val file = context.getDatabasePath("updates.db")
      if (!file.exists()) return@AsyncFunction false
      val uuid = UUID.fromString(id)
      val blob = ByteBuffer.allocate(16).putLong(uuid.mostSignificantBits).putLong(uuid.leastSignificantBits).array()
      val key = blob.joinToString("") { "%02x".format(it) }
      SQLiteDatabase.openDatabase(file.path, null, SQLiteDatabase.OPEN_READWRITE or SQLiteDatabase.ENABLE_WRITE_AHEAD_LOGGING).use { db ->
        val counts = ContentValues().apply {
          put("successful_launch_count", 0)
          put("failed_launch_count", 1)
        }
        // The id is a blob, which can't be an argument here; it is only hex digits.
        db.update("updates", counts, "id = x'$key'", null) > 0
      }
    }
  }
}
