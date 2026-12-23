// The app on a paired phone (internal/daemon/lan.go), organised as the desktop
// app is: Home, the sidebar's projects (PhoneHome.tsx); a project, with its
// chat, agents and pull requests as tabs (PhoneProject.tsx); an agent, with
// its chat, changes, evidence and pull request (PhoneAgent.tsx); and the
// places behind them: notifications, search, media, pages, issues, past
// agents, usage and a pull request's files.
//
// Where you are is the page's fragment (route.ts), so the phone's back
// gesture goes back (nav.ts), an open sheet first (sheetHistory.ts). The chats
// are the same ChatTab the desktop app has.
//
// Each chat says what it is doing as it does it (lib/chatActivity.ts): the
// tool call it runs, thinking, writing, a permission to give, with how long
// its turn has taken, and how its last turn left it otherwise. The lists read
// only each chat's latest turn for that (peekThread), and a chat that said
// something since this phone last showed it is marked new (seen.ts).
//
// When the phone sleeps or the tunnel drops, the stream of events is followed
// again (reconnect.ts) under a "Reconnecting…" bar, and everything is read
// again once it's back, so nothing sent meanwhile goes missing.
//
// What a phone may do is its scopes, which the daemon enforces: controlling an
// agent takes "chat", a verdict on its work "answer", its todo list "todos",
// merging it or declining it "merge", confirmed here, and creating agents and
// changing schedules "agents".
import { useEffect, useMemo, useRef, useState } from 'react';
import type * as T from '../../shared/api';
import { openAgentEvent } from '../components/chat/AgentPermissionCard';
import { ReviewV2 } from '../components/v2/ReviewV2';
import { useT } from '../lib/i18n';
import { closePage, useOpenedPage } from '../lib/pages';
import { phoneDecides, PhoneReviewContext, type PhoneReview } from '../lib/phoneReview';
import { PhoneMode } from '../lib/useDictation';
import { useRoute, type Nav } from './nav';
import { PhoneAgent } from './PhoneAgent';
import { PhoneArchived } from './PhoneArchived';
import { useChats, type Chats } from './PhoneChats';
import { ConnectionBar } from './PhoneConnection';
import { ScreenHeader, type HeaderNav } from './PhoneHeader';
import { PhoneHome } from './PhoneHome';
import { PhoneIssuesScreen } from './PhoneIssues';
import { PhoneMediaScreen } from './PhoneMedia';
import { PhoneNotifications } from './PhoneNotifications';
import { PhonePage, PhonePagesScreen } from './PhonePages';
import { PhoneProject, type Can } from './PhoneProject';
import { PhonePullFiles, PhonePullFilesScreen } from './PhonePullFiles';
import { PhoneSearch } from './PhoneSearch';
import { Switcher } from './PhoneSwitcher';
import { PhoneSchedulesScreen } from './PhoneSchedules';
import { PhoneUsageScreen } from './PhoneUsage';
import { projectOf, routeHash, samePlace, type Route } from './route';
import { useHomeGroups, type HomeData } from './useHomeGroups';

export function PhoneApp({ phone }: { phone: T.LANPhone }) {
  const [route, nav] = useRoute();
  // A project's chat links to its agent on an agent's permission request,
  // and back from there is back to the project's chat.
  const navRef = useRef(nav);
  navRef.current = nav;
  const routeRef = useRef(route);
  routeRef.current = route;
  useEffect(() => {
    const open = (e: Event) => navRef.current.open({ kind: 'agent', ref: (e as CustomEvent<string>).detail });
    window.addEventListener(openAgentEvent, open);
    return () => window.removeEventListener(openAgentEvent, open);
  }, []);
  // A page opened from the chat that published it (lib/pages.ts).
  const page = useOpenedPage();
  useEffect(() => {
    if (!page) return;
    closePage();
    navRef.current.open({ kind: 'page', project: page.project, id: page.page.id });
  }, [page]);
  // The phone's own CSS (styles.css) keys on this, portals included.
  useEffect(() => {
    document.documentElement.dataset.phone = '';
    return () => void delete document.documentElement.dataset.phone;
  }, []);
  const chats = useChats(phone);
  const home = useHomeGroups();
  const here = routeHash(route);
  const [switching, setSwitching] = useState(false);
  useEffect(() => setSwitching(false), [here]);
  // The chats that want you somewhere else, for the header to say so: you
  // needn't go back to Home to find out.
  const elsewhere = chats.rows.filter((r) => !samePlace(r.route, route) && (r.status.tone === 'urgent' || r.unread));
  const header: HeaderNav = {
    back: nav.back,
    switcher: () => setSwitching(true),
    waiting: elsewhere.length,
    urgent: elsewhere.some((r) => r.status.tone === 'urgent'),
  };
  const scopes = phone.scopes ?? [];
  const can: Can = { merge: scopes.includes('merge'), control: scopes.includes('chat'), todos: scopes.includes('todos'), create: scopes.includes('agents') };
  // The review: the lead chat's evidence cards and a finished agent's card
  // open the desktop's carousel, limited to what a phone may reach and decide
  // (lib/phoneReview.ts).
  const { verdicts, merge: merges } = phoneDecides(phone.scopes);
  const review = useMemo<PhoneReview>(
    () => ({
      verdicts,
      merge: merges,
      files: (project, pr) => <PhonePullFiles project={project} pr={pr} />,
      // Its screen is gone with it: its project's agents take its place.
      declined: (ref) => routeRef.current.kind === 'agent' && routeRef.current.ref === ref && navRef.current.swap({ kind: 'project', project: ref.split('/')[0], tab: 'agents' }),
    }),
    [verdicts, merges],
  );
  // The review's way to an agent's chat: nowhere to go when it is on screen.
  const chatOf = route.kind === 'agent' && !route.tab ? route.ref : undefined;
  return (
    // The page runs under the notch and the home bar (web.html's
    // viewport-fit=cover), and keeps clear of them itself.
    <PhoneMode.Provider value>
      <PhoneReviewContext.Provider value={review}>
        <ReviewV2 onOpenChat={(item) => item.ref !== chatOf && nav.open({ kind: 'agent', ref: item.ref })}>
          <div className="flex h-dvh flex-col pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)] pr-[env(safe-area-inset-right)] pt-[env(safe-area-inset-top)]" data-phone-app>
            <ConnectionBar />
            <Screen route={route} nav={nav} phone={phone} chats={chats} home={home} can={can} header={header} />
            <Switcher
              open={switching}
              onOpenChange={setSwitching}
              chats={chats}
              groups={home.groups}
              here={here}
              project={projectOf(route)}
              onPick={(next) => {
                setSwitching(false);
                if (next.kind === 'list') nav.home();
                else nav.swap(next);
              }}
            />
          </div>
        </ReviewV2>
      </PhoneReviewContext.Provider>
    </PhoneMode.Provider>
  );
}

// Screen is the route's screen, each in a file of its own.
function Screen({ route, nav, phone, chats, home, can, header }: { route: Route; nav: Nav; phone: T.LANPhone; chats: Chats; home: HomeData; can: Can; header: HeaderNav }) {
  const t = useT();
  switch (route.kind) {
    case 'list':
      return <PhoneHome phone={phone} chats={chats} home={home} onOpen={nav.open} />;
    case 'notifications':
      return <PhoneNotifications header={<ScreenHeader title={t('web.phone.notifications')} header={header} />} onOpen={nav.open} />;
    case 'project':
    case 'pulls': {
      const tab = route.kind === 'pulls' ? { tab: 'pulls' as const, highlight: route.pr } : { tab: route.tab ?? ('chat' as const) };
      return <PhoneProject key={route.project} project={route.project} {...tab} chats={chats} counts={home.counts} can={can} header={header} nav={nav} />;
    }
    case 'agent':
      return <PhoneAgent agentRef={route.ref} tab={route.tab ?? 'chat'} chats={chats} can={can} header={header} nav={nav} />;
    case 'media':
      return (
        <PhoneMediaScreen
          // A project's filters are its own: another project's screen starts afresh.
          key={route.project}
          project={route.project}
          change={can.control}
          header={(subtitle) => <ScreenHeader title={t('web.phone.mediaTitle')} subtitle={subtitle} header={header} />}
        />
      );
    case 'archived':
      return <PhoneArchived key={route.ref} agentRef={route.ref} tab={route.tab ?? 'chat'} can={can} header={header} nav={nav} />;
    case 'pages':
      return <PhonePagesScreen project={route.project} header={(subtitle) => <ScreenHeader title={t('web.phone.pages')} subtitle={subtitle} header={header} />} onOpen={nav.open} />;
    case 'page':
      return <PhonePage key={`${route.project}/${route.id}`} project={route.project} id={route.id} header={header} />;
    case 'issues':
      return <PhoneIssuesScreen key={route.project} project={route.project} header={(subtitle) => <ScreenHeader title={t('issues.title')} subtitle={subtitle} header={header} />} onOpen={nav.open} />;
    case 'search':
      return <PhoneSearch nav={nav} />;
    case 'schedules':
      return (
        <PhoneSchedulesScreen
          key={route.project}
          project={route.project}
          can={can.create}
          header={(subtitle) => <ScreenHeader title={t('schedules.title')} subtitle={subtitle} header={header} />}
          onOpen={nav.open}
        />
      );
    case 'usage':
      return (
        <PhoneUsageScreen
          project={route.project}
          header={(subtitle) => <ScreenHeader title={t('web.phone.usageTitle')} subtitle={subtitle} header={header} />}
          // Another project's ledger replaces this one's: back still goes
          // to where the screen was opened from.
          onProject={(next) => nav.swap({ kind: 'usage', project: next })}
          onOpenAgent={(ref) => nav.open({ kind: 'agent', ref })}
        />
      );
    case 'pullFiles':
      return (
        <PhonePullFilesScreen
          key={`${route.project}#${route.pr}`}
          project={route.project}
          number={route.pr}
          header={(title, subtitle) => <ScreenHeader title={title} subtitle={subtitle} header={header} />}
        />
      );
  }
}
