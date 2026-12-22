// Tells expo-updates that an update over the air doesn't work
// (UpdateRecoveryModule.kt), which its own JavaScript API can't. It is null
// on iOS, on the web and in Expo Go.
import { requireOptionalNativeModule } from 'expo-modules-core';

interface UpdateRecoveryModule {
  // markFailed says whether that update was there to mark.
  markFailed(id: string): Promise<boolean>;
}

export const UpdateRecovery = requireOptionalNativeModule<UpdateRecoveryModule>('UpdateRecovery');
