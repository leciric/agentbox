// Where the hub sends the in-app browser back to after signing in
// (connection/hub.ts). openAuthSessionAsync reads that address itself; this
// screen is for the link opening the app as well (Android), and for the web
// build's window, which hands it to the window that opened it. It goes back
// to the machines (the pairing screen) or, with one chosen, home: "/" is
// guarded while no machine is, and a redirect there would show nothing.
import { Redirect } from 'expo-router';
import * as WebBrowser from 'expo-web-browser';
import { useSession } from '../connection/session.ts';

WebBrowser.maybeCompleteAuthSession();

export default function HubConnectScreen() {
  const session = useSession();
  return <Redirect href={session ? '/' : '/pair'} />;
}
