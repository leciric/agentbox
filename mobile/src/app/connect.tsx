// Where AgentBox Connect sends the in-app browser back to after signing in
// (connection/connectSession.ts). openAuthSessionAsync reads that address
// itself; this screen is for the link opening the app as well (Android), and
// for the web build's window, which hands it to the window that opened it. It
// goes back to the computers (the pairing screen) or, with one open, home: "/"
// is guarded while none is, and a redirect there would show nothing.
import { Redirect } from 'expo-router';
import * as WebBrowser from 'expo-web-browser';
import { useSession } from '../connection/session.ts';

WebBrowser.maybeCompleteAuthSession();

export default function ConnectScreen() {
  const session = useSession();
  return <Redirect href={session ? '/' : '/pair'} />;
}
