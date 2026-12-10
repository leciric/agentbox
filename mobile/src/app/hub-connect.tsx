// Where the hub sends the in-app browser back to after signing in
// (connection/hub.ts). openAuthSessionAsync reads that address itself; this
// screen is for the link opening the app as well (Android), and for the web
// build's window, which hands it to the window that opened it.
import { Redirect } from 'expo-router';
import * as WebBrowser from 'expo-web-browser';

WebBrowser.maybeCompleteAuthSession();

export default function HubConnectScreen() {
  return <Redirect href="/" />;
}
