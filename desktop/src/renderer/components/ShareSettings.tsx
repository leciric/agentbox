import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ChevronDown,
  Copy,
  Link2,
  Lock,
  ArrowDownLeft,
  ArrowUpRight,
  Monitor,
  RefreshCw,
  Search,
  Share2,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { toast } from "sonner";
import type * as T from "../../shared/api";
import { api } from "../lib/api";
import { formatTokens } from "../lib/chat";
import {
  choose,
  matching,
  peerLimit,
  peerStatus,
  preview,
  reached,
  remoteAccessLevel,
} from "../lib/sharePeers";
import { maxShareSlots, parseSlots } from "../lib/shareSlots";
import { formatDate, formatDateTime, t, useT } from "../lib/i18n";
import type { SettingGroup } from "../lib/settingsSearch";
import { cn, errorMessage, timeAgo } from "../lib/utils";
import { SyncDialog } from "./SyncDialog";
import { Button } from "./ui/button";
import { Panel } from "./ui/card";
import { Field, Input } from "./ui/input";
import { Select, SelectOption } from "./ui/select";
import { Switch } from "./ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { SettingNote } from "./ui/settings";

// Settings → Other AgentBoxes: sharing projects with another AgentBox
// (internal/daemon/sharepeers.go and shareremote.go), a section of its own,
// apart from the phone. Sharing goes two ways, and the page says which at every
// step, in this order:
//
//   - Pair: a one-time link for another AgentBox to paste (it reaches your
//     projects), or its link pasted here (you reach its projects).
//   - You share: the AgentBoxes given a link, each a row with its access (the
//     AccessSelect) and, opened, its projects, limits and activity.
//   - Shared with you: the AgentBoxes whose links were pasted here, each a row
//     with the access its owner gave you, in the same AccessSelect, read-only
//     since only the owner can change it, and what its leads may message.
//   - This AgentBox: what the others call it, and the default agent limit.

export function shareGroups(): SettingGroup[] {
  return [
    {
      id: "share-pair",
      title: t("share.pair.title"),
      description: t("share.pair.description"),
      cards: true,
      entries: [
        {
          id: "share-pair",
          description: t("share.pair.giveText"),
          label: t("share.pair.title"),
          keywords: t("peers.peersKeywords"),
          render: () => <SharePair />,
        },
      ],
    },
    {
      id: "share-out",
      title: t("share.peers.heading"),
      description: t("share.peers.description"),
      cards: true,
      entries: [
        {
          id: "share-peers",
          description: t("peers.peersDescription"),
          label: t("share.peers.heading"),
          keywords: t("peers.peersKeywords"),
          render: () => <SharePeers />,
        },
      ],
    },
    {
      id: "share-in",
      title: t("share.remotes.heading"),
      description: t("share.remotes.description"),
      cards: true,
      entries: [
        {
          id: "share-join",
          description: t("peers.joinDescription"),
          label: t("share.remotes.heading"),
          keywords: t("peers.joinKeywords"),
          render: () => <ShareRemotes />,
        },
      ],
    },
    {
      id: "share-self",
      title: t("share.self.heading"),
      description: t("share.self.description"),
      cards: true,
      entries: [
        {
          id: "share-self",
          description: t("peers.slotsDetails"),
          label: t("share.self.heading"),
          keywords: t("share.self.keywords"),
          render: () => <ShareSelf />,
        },
      ],
    },
  ];
}

function useShare() {
  return useQuery({ queryKey: ["share"], queryFn: api.share });
}

// The peer whose card is open, shared by the pairing card (a new peer opens)
// and the list.
let openPeer: string | null = null;
const openListeners = new Set<(id: string | null) => void>();
function setOpenPeer(id: string | null) {
  openPeer = id;
  for (const l of openListeners) l(id);
}
function useOpenPeer(): [string | null, (id: string | null) => void] {
  const [id, setId] = useState(openPeer);
  useEffect(() => {
    openListeners.add(setId);
    return () => void openListeners.delete(setId);
  }, []);
  return [id, setOpenPeer];
}

// The access levels, each allowing what the one before it does and more
// (api.ShareAccessView and the rest).
const accessLevels = ["view", "chat", "full"] as const;

// accessHint is what a level allows, in one line.
function accessHint(access: string): string {
  if (access === "view") return t("share.access.viewHint");
  if (access === "chat") return t("share.access.chatHint");
  return t("share.access.fullHint");
}

// AccessSelect is the one control for access, on both sides: what you give a
// paired AgentBox (onChange), and what one gave you (no onChange: shown, not
// changed, since only its owner can). An empty value is unknown yet.
function AccessSelect({
  label,
  value,
  onChange,
  note,
  data,
}: {
  label: string;
  value: string;
  onChange?: (access: string) => void;
  note?: string;
  data: string;
}) {
  const t = useT();
  return (
    <div
      className="grid w-full min-w-0 grid-cols-[minmax(0,1fr)] gap-1 sm:w-80 sm:shrink-0"
      data-share-access={value || "unknown"}
      data-share-access-side={data}
    >
      <span className="text-caption font-medium text-subtle">{label}</span>
      {/* Read-only, it looks like the one you change, not faded: it's a
          value, set on the other side. */}
      <Select
        aria-label={label}
        className="h-8 disabled:cursor-default disabled:border-line disabled:bg-transparent disabled:opacity-100"
        value={value}
        disabled={!onChange}
        placeholder={t("share.access.unknown")}
        onChange={(v) => onChange?.(v)}
      >
        {accessLevels.map((level) => (
          <SelectOption key={level} value={level}>
            {accessText(level)}
          </SelectOption>
        ))}
      </Select>
      <span className="flex min-w-0 items-start gap-1 break-words text-caption text-faint [overflow-wrap:anywhere]">
        {!onChange && <Lock className="mt-0.5 size-3 shrink-0" />}
        <span className="min-w-0">
          {[value && accessHint(value), note].filter(Boolean).join(". ")}
        </span>
      </span>
    </div>
  );
}

// Direction is the strip atop each list that says which way it shares: your
// projects to these AgentBoxes, or theirs to you.
function Direction({
  out,
  children,
  aside,
}: {
  out: boolean;
  children: string;
  aside?: ReactNode;
}) {
  const Icon = out ? ArrowUpRight : ArrowDownLeft;
  return (
    <div
      className="flex min-h-10 min-w-0 items-center gap-2 border-b border-line-faint py-1.5 pl-5 pr-3 text-caption text-subtle"
      data-share-direction={out ? "out" : "in"}
    >
      <Icon className="size-3.5 shrink-0 text-brand-300" />
      <span className="min-w-0 flex-1 break-words">{children}</span>
      {aside}
    </div>
  );
}

// EmptyList is what either list says with nobody in it.
function EmptyList({
  title,
  text,
  data,
}: {
  title: string;
  text: string;
  data: string;
}) {
  return (
    <div
      className="grid justify-items-center gap-1 px-5 pb-8 pt-6 text-center"
      data-share-empty={data}
    >
      <span className="mb-1 flex size-9 items-center justify-center rounded-xl bg-surface text-subtle">
        <Monitor className="size-4" />
      </span>
      <p className="text-ui font-medium text-secondary">{title}</p>
      <p className="max-w-sm text-caption text-subtle">{text}</p>
    </div>
  );
}

// SharePair pairs another AgentBox either way: a link for it, or its link.
function SharePair() {
  const t = useT();
  const share = useShare();
  const queryClient = useQueryClient();
  const st = share.data;
  // Pairing goes through the phone page: off, it says so in the app's words.
  const lanOn = !!useQuery({ queryKey: ["lan"], queryFn: api.lan }).data
    ?.enabled;
  const [pairing, setPairing] = useState<T.SharePairing | null>(null);
  const pair = useMutation({
    mutationFn: api.pairShare,
    onSuccess: setPairing,
    onError: (err) =>
      toast.error(t("peers.pairFailed"), { description: errorMessage(err) }),
  });
  const [link, setLink] = useState("");
  const join = useMutation({
    mutationFn: () => api.addShareRemote(link.trim()),
    onSuccess: (r) => {
      setLink("");
      toast.success(t("peers.joinedToast", { name: r.name }));
      void queryClient.invalidateQueries({ queryKey: ["share"] });
      void queryClient.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  // The link goes once another AgentBox pairs with it, and the new one's
  // card opens to choose what it reaches.
  const peers = st?.peers;
  const before = useRef<string[] | null>(null);
  useEffect(() => {
    if (!peers) return;
    const had = before.current;
    before.current = peers.map((p) => p.id);
    if (!had || !pairing) return;
    const fresh = peers.find((p) => !had.includes(p.id));
    if (fresh) {
      setPairing(null);
      setOpenPeer(fresh.id);
      toast.success(t("peers.pairedToast", { name: fresh.name }));
    }
  }, [peers, pairing, t]);
  if (!st) return null;
  return (
    <Panel data-share-pair>
      <div className="grid min-w-0 gap-4 px-5 py-4 md:grid-cols-2 md:gap-0 md:divide-x md:divide-line-faint">
        <div className="grid min-w-0 content-start gap-2 md:pr-5">
          <div>
            <p className="text-ui font-medium text-secondary">
              {t("share.pair.giveTitle")}
            </p>
            <p className="text-caption text-subtle">
              {t("share.pair.giveText")}
            </p>
          </div>
          {pairing ? (
            <PairingLink pairing={pairing} onDone={() => setPairing(null)} />
          ) : (
            <div>
              <Button
                size="sm"
                variant="secondary"
                data-share-make
                disabled={!st.ready || pair.isPending}
                onClick={() => pair.mutate()}
              >
                <Share2 className="size-3.5" /> {t("share.pair.make")}
              </Button>
            </div>
          )}
          {!st.ready && (
            <SettingNote>
              {lanOn
                ? t("peers.noAddress", { error: st.error ?? "" })
                : t("peers.phonesOff")}
            </SettingNote>
          )}
        </div>
        <form
          className="grid min-w-0 content-start gap-2 border-t border-line-faint pt-4 md:border-t-0 md:pl-5 md:pt-0"
          data-share-join
          onSubmit={(e) => {
            e.preventDefault();
            if (link.trim()) join.mutate();
          }}
        >
          <div>
            <p className="text-ui font-medium text-secondary">
              {t("share.pair.takeTitle")}
            </p>
            <p className="text-caption text-subtle">
              {t("share.pair.takeText")}
            </p>
          </div>
          <div className="flex min-w-0 gap-2">
            <Input
              className="h-8 min-w-0 flex-1"
              data-share-link-input
              aria-label={t("share.pair.takeTitle")}
              placeholder={t("peers.linkPlaceholder")}
              value={link}
              onChange={(e) => setLink(e.target.value)}
            />
            <Button
              size="sm"
              variant="primary"
              type="submit"
              data-share-join-button
              disabled={!link.trim() || join.isPending}
              className="shrink-0"
            >
              {t("peers.join")}
            </Button>
          </div>
        </form>
      </div>
    </Panel>
  );
}

function PairingLink({
  pairing,
  onDone,
}: {
  pairing: T.SharePairing;
  onDone: () => void;
}) {
  const t = useT();
  const copy = () =>
    void navigator.clipboard.writeText(pairing.link).then(
      () => toast.success(t("peers.copied")),
      (err: unknown) => toast.error(errorMessage(err)),
    );
  return (
    <div
      className="grid min-w-0 gap-2 rounded-xl border border-line bg-surface px-3 py-2.5"
      data-share-link
    >
      <div className="flex min-w-0 items-center gap-2">
        <Link2 className="size-4 shrink-0 text-subtle" />
        <code
          className="min-w-0 flex-1 truncate font-mono text-caption text-primary"
          title={pairing.link}
          data-share-link-text
        >
          {pairing.link}
        </code>
      </div>
      <p className="text-caption text-subtle">
        {t("share.pair.linkNote", {
          time: formatDateTime(new Date(pairing.expires)),
        })}
      </p>
      <div className="flex gap-2">
        <Button size="sm" variant="secondary" onClick={copy}>
          <Copy className="size-3.5" /> {t("peers.copy")}
        </Button>
        <Button size="sm" variant="ghost" onClick={onDone}>
          {t("common.cancel")}
        </Button>
      </div>
    </div>
  );
}

function SharePeers() {
  const t = useT();
  const share = useShare();
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const local = useMemo(
    () => (projects.data ?? []).filter((x) => !x.remote),
    [projects.data],
  );
  const [open, setOpen] = useOpenPeer();
  const st = share.data;
  if (!st) return null;
  return (
    <Panel data-share-peers>
      <Direction out>{t("share.direction.out")}</Direction>
      {st.peers.length === 0 ? (
        <EmptyList
          data="peers"
          title={t("share.peers.emptyTitle")}
          text={t("share.peers.emptyText")}
        />
      ) : (
        <ul className="divide-y divide-line-faint" data-share-peer-list>
          {st.peers.map((p) => (
            <PeerCard
              key={p.id}
              peer={p}
              slots={st.slots}
              local={local}
              open={open === p.id}
              onToggle={() => setOpen(open === p.id ? null : p.id)}
            />
          ))}
        </ul>
      )}
    </Panel>
  );
}

// usePeerUpdate saves a peer's change, showing it at once.
function usePeerUpdate(id: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (req: T.UpdateSharePeerRequest) => api.updateSharePeer(id, req),
    onMutate: async (req) => {
      await queryClient.cancelQueries({ queryKey: ["share"] });
      const prev = queryClient.getQueryData<T.ShareStatus>(["share"]);
      if (prev)
        queryClient.setQueryData<T.ShareStatus>(["share"], {
          ...prev,
          peers: prev.peers.map((x) => (x.id === id ? { ...x, ...req } : x)),
        });
      return { prev };
    },
    onError: (err, _req, ctx) => {
      if (ctx?.prev) queryClient.setQueryData(["share"], ctx.prev);
      toast.error(errorMessage(err));
    },
    onSettled: () =>
      void queryClient.invalidateQueries({ queryKey: ["share"] }),
  });
}

function StatusDot({ peer }: { peer: T.SharePeer }) {
  const status = peerStatus(peer);
  return (
    <span
      data-share-status={status}
      className={cn(
        "absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full",
        status === "online" ? "bg-emerald-400" : "bg-line-strong",
      )}
    />
  );
}

function statusText(peer: T.SharePeer): string {
  switch (peerStatus(peer)) {
    case "online":
      return t("share.status.online");
    case "seen":
      return t("share.status.seen", { when: timeAgo(peer.lastSeen) });
  }
  return t("share.status.never");
}

function accessText(access: string): string {
  if (access === "view") return t("peers.access.view");
  if (access === "chat") return t("peers.access.chat");
  return t("peers.access.full");
}

function PeerCard({
  peer: p,
  slots,
  local,
  open,
  onToggle,
}: {
  peer: T.SharePeer;
  slots: number;
  local: T.Project[];
  open: boolean;
  onToggle: () => void;
}) {
  const t = useT();
  const update = usePeerUpdate(p.id);
  const reach = reached(p, local);
  const limit = peerLimit(p, slots);
  const names = preview(
    reach.map((n) => local.find((x) => x.name === n)?.displayName || n),
    3,
  );
  return (
    <li
      className={cn("min-w-0", open && "bg-surface/40")}
      data-share-peer={p.id}
    >
      <div className="flex min-w-0 flex-wrap items-start gap-x-4 gap-y-2 px-5 py-3">
        <button
          type="button"
          aria-expanded={open}
          data-share-peer-toggle
          className="-mx-2 -my-1 flex min-w-0 flex-1 basis-64 items-center gap-3 rounded-lg px-2 py-1 text-left transition-colors hover:bg-surface/60"
          onClick={onToggle}
        >
          <span className="relative flex size-8 shrink-0 items-center justify-center rounded-lg bg-surface text-subtle">
            <Monitor className="size-4" />
            <StatusDot peer={p} />
          </span>
          <span className="grid min-w-0 flex-1 gap-0.5">
            <span className="flex min-w-0 items-baseline gap-2">
              <span className="truncate text-ui font-medium text-primary">
                {p.name}
              </span>
              <span
                className={cn(
                  "shrink-0 text-caption",
                  p.online ? "text-emerald-300" : "text-subtle",
                )}
              >
                {statusText(p)}
              </span>
            </span>
            <span
              className="truncate text-caption text-subtle"
              data-share-summary
            >
              {p.allProjects
                ? t("share.summary.all")
                : t("share.summary.projects", { count: reach.length })}
              {" · "}
              {t("share.summary.slots", { n: limit })}
            </span>
            {!p.allProjects && reach.length > 0 && (
              <span
                className="truncate text-caption text-faint"
                data-share-names
              >
                {names.names.join(", ")}
                {names.more > 0 &&
                  ` ${t("share.summary.more", { n: names.more })}`}
              </span>
            )}
          </span>
          {p.running > 0 && (
            <span className="shrink-0 rounded-full bg-brand-500/15 px-2 py-0.5 text-caption tabular-nums text-brand-300">
              {t("share.summary.running", { n: p.running })}
            </span>
          )}
          <ChevronDown
            className={cn(
              "size-4 shrink-0 text-subtle transition-transform",
              open && "rotate-180",
            )}
          />
        </button>
        <AccessSelect
          label={t("share.access.theirs")}
          value={p.access || "full"}
          data="out"
          onChange={(access) => update.mutate({ access })}
        />
      </div>
      {open && <PeerEditor peer={p} slots={slots} local={local} />}
    </li>
  );
}

function PeerEditor({
  peer: p,
  slots,
  local,
}: {
  peer: T.SharePeer;
  slots: number;
  local: T.Project[];
}) {
  const t = useT();
  const queryClient = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const revoke = useMutation({
    mutationFn: () => api.removeSharePeer(p.id),
    onSuccess: () => {
      toast(t("peers.unpairedToast", { name: p.name }));
      void queryClient.invalidateQueries({ queryKey: ["share"] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <div
      className="grid min-w-0 gap-3 px-5 pb-4 sm:pl-16"
      data-share-editor={p.id}
    >
      <Tabs defaultValue="projects" className="grid min-w-0 gap-3">
        <TabsList className="justify-self-start">
          <TabsTrigger value="projects">{t("share.tab.projects")}</TabsTrigger>
          <TabsTrigger value="permissions">
            {t("share.tab.permissions")}
          </TabsTrigger>
          <TabsTrigger value="activity">{t("share.tab.activity")}</TabsTrigger>
        </TabsList>
        <TabsContent value="projects" className="min-w-0">
          <ProjectPicker peer={p} local={local} />
        </TabsContent>
        <TabsContent value="permissions" className="min-w-0">
          <PeerPermissions peer={p} slots={slots} />
        </TabsContent>
        <TabsContent value="activity" className="min-w-0">
          <PeerActivity peer={p} />
        </TabsContent>
      </Tabs>
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 border-t border-line-faint pt-3">
        <p className="min-w-0 flex-1 break-words text-caption text-faint [overflow-wrap:anywhere]">
          {t("defaults.phone.pairedOn", {
            date: formatDate(new Date(p.paired)),
          })}
          {p.lastAddr &&
            ` · ${t("defaults.phone.fromAddr", { addr: p.lastAddr })}`}
        </p>
        {confirm ? (
          <div
            className="flex shrink-0 items-center gap-2"
            data-share-unpair-confirm
          >
            <span className="text-caption text-secondary">
              {t("share.unpair.confirm", { name: p.name })}
            </span>
            <Button
              size="sm"
              variant="destructive"
              disabled={revoke.isPending}
              onClick={() => revoke.mutate()}
            >
              {t("defaults.phone.unpair")}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setConfirm(false)}>
              {t("common.cancel")}
            </Button>
          </div>
        ) : (
          <Button
            size="sm"
            variant="danger"
            className="shrink-0"
            data-share-unpair
            onClick={() => setConfirm(true)}
          >
            {t("defaults.phone.unpair")}
          </Button>
        )}
      </div>
    </div>
  );
}

// ProjectPicker chooses what a peer reaches: every project, or those ticked,
// found by search and turned on or off together.
function ProjectPicker({
  peer: p,
  local,
}: {
  peer: T.SharePeer;
  local: T.Project[];
}) {
  const t = useT();
  const update = usePeerUpdate(p.id);
  const [query, setQuery] = useState("");
  const [only, setOnly] = useState(false);
  const order = local.map((x) => x.name);
  const selected = reached({ allProjects: false, projects: p.projects }, local);
  const chosen = new Set(selected);
  const shown = matching(
    only ? local.filter((x) => chosen.has(x.name)) : local,
    query,
  );
  const save = (next: string[]) => update.mutate({ projects: next });
  const allShownOn = shown.length > 0 && shown.every((x) => chosen.has(x.name));
  const noneShownOn = shown.every((x) => !chosen.has(x.name));
  return (
    <div className="grid min-w-0 gap-3" data-share-projects>
      <label className="flex min-w-0 items-start gap-3">
        <Switch
          className="mt-0.5"
          checked={p.allProjects}
          data-share-all
          onCheckedChange={(on) => update.mutate({ allProjects: on })}
        />
        <span className="grid min-w-0 gap-0.5">
          <span className="text-ui text-secondary">
            {t("share.projects.all")}
          </span>
          <span className="text-caption text-subtle">
            {t("share.projects.allHint", { count: local.length })}
          </span>
        </span>
      </label>
      {!p.allProjects && (
        <div className="grid min-w-0 overflow-hidden rounded-xl border border-line">
          <div className="flex min-w-0 flex-wrap items-center gap-2 border-b border-line-faint px-2.5 py-2">
            <div className="relative min-w-40 flex-1">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-subtle" />
              <Input
                className="h-8 pl-8"
                data-share-search
                aria-label={t("share.projects.search")}
                placeholder={t("share.projects.search")}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>
            <TabsList>
              <button
                type="button"
                aria-pressed={!only}
                className={segment(!only)}
                onClick={() => setOnly(false)}
              >
                {t("share.projects.showAll", { n: local.length })}
              </button>
              <button
                type="button"
                aria-pressed={only}
                data-share-only-selected
                className={segment(only)}
                onClick={() => setOnly(true)}
              >
                {t("share.projects.showSelected", { n: selected.length })}
              </button>
            </TabsList>
          </div>
          <div className="flex min-w-0 items-center gap-2 px-3 py-1.5 text-caption">
            <span
              className="min-w-0 flex-1 truncate tabular-nums text-subtle"
              data-share-count
            >
              {t("share.projects.count", {
                selected: selected.length,
                total: local.length,
              })}
            </span>
            <Button
              size="sm"
              variant="ghost"
              className="h-7 px-2"
              data-share-select-all
              disabled={allShownOn}
              onClick={() =>
                save(
                  choose(
                    selected,
                    shown.map((x) => x.name),
                    true,
                    order,
                  ),
                )
              }
            >
              {query
                ? t("share.projects.selectShown", { n: shown.length })
                : t("share.projects.selectAll")}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="h-7 px-2"
              data-share-select-none
              disabled={noneShownOn}
              onClick={() =>
                save(
                  choose(
                    selected,
                    shown.map((x) => x.name),
                    false,
                    order,
                  ),
                )
              }
            >
              {t("share.projects.selectNone")}
            </Button>
          </div>
          {shown.length === 0 ? (
            <p className="px-3 pb-3 text-caption text-subtle">
              {query
                ? t("share.projects.noMatch", { query })
                : t("peers.nothingShared")}
            </p>
          ) : (
            <ul
              className="grid max-h-72 min-w-0 grid-cols-1 gap-px overflow-y-auto px-1.5 pb-1.5 sm:grid-cols-2"
              data-share-project-list
            >
              {shown.map((x) => {
                const on = chosen.has(x.name);
                return (
                  <li key={x.name} className="min-w-0">
                    <label
                      data-share-project={x.name}
                      className={cn(
                        "flex min-w-0 cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 text-ui transition-colors",
                        on
                          ? "bg-brand-500/10 text-primary"
                          : "text-secondary hover:bg-surface",
                      )}
                    >
                      <input
                        type="checkbox"
                        className="size-3.5 shrink-0 accent-brand-500"
                        checked={on}
                        onChange={(e) =>
                          save(
                            choose(selected, [x.name], e.target.checked, order),
                          )
                        }
                      />
                      <span className="min-w-0 truncate">
                        {x.displayName || x.name}
                      </span>
                    </label>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}

const segment = (on: boolean) =>
  cn(
    "inline-flex h-7 items-center whitespace-nowrap rounded-md px-2.5 text-caption font-medium tabular-nums transition-all",
    on
      ? "bg-surface-strong text-title shadow-[0_1px_2px_var(--ab-shadow-soft)]"
      : "text-muted hover:text-primary",
  );

function PeerPermissions({
  peer: p,
  slots,
}: {
  peer: T.SharePeer;
  slots: number;
}) {
  const t = useT();
  const update = usePeerUpdate(p.id);
  return (
    <div className="grid min-w-0 gap-4">
      <div className="grid min-w-0 gap-3 sm:grid-cols-2">
        <Field
          label={t("peers.slots")}
          hint={t("peers.running", {
            running: p.running,
            slots: peerLimit(p, slots),
          })}
        >
          <Select
            aria-label={t("peers.slots")}
            value={String(p.slots)}
            onChange={(v) => update.mutate({ slots: Number(v) })}
          >
            <SelectOption value="-1">
              {t("peers.slotsDefault", { n: slots })}
            </SelectOption>
            {[0, 1, 2, 3, 4, 6, 8, 12, 16].map((n) => (
              <SelectOption key={n} value={String(n)}>
                {String(n)}
              </SelectOption>
            ))}
          </Select>
        </Field>
      </div>
      {/* Agents its chat messages ask to run on its own computer
          (internal/daemon/sharemachines.go): on its accounts, not your slots. */}
      <PeerSwitch
        id={`share-own-machine-${p.id}`}
        data="own-machine"
        checked={p.ownMachine}
        onChange={(on) => update.mutate({ ownMachine: on })}
        label={t("peers.ownMachine")}
        detail={
          p.ownMachine
            ? p.machine
              ? t("peers.ownMachineOn", { name: p.name })
              : t("peers.ownMachineAway", { name: p.name })
            : t("peers.ownMachineOff")
        }
      />
      {/* Syncing (internal/daemon/sync.go): it copies the data of the projects
          it reaches, and merges its own into this AgentBox. */}
      <PeerSwitch
        id={`share-sync-${p.id}`}
        data="sync"
        checked={p.sync}
        onChange={(on) => update.mutate({ sync: on })}
        label={t("peers.sync.allow")}
        detail={
          p.sync
            ? t("peers.sync.allowOn", { name: p.name })
            : t("peers.sync.allowOff")
        }
      />
      {/* Its agents moving here (internal/daemon/movepeer.go): they become
          this AgentBox's, and run on its accounts. */}
      <PeerSwitch
        id={`share-agents-${p.id}`}
        data="agents"
        checked={p.agents}
        onChange={(on) => update.mutate({ agents: on })}
        label={t("peers.agents.allow")}
        detail={
          p.agents
            ? t("peers.agents.allowOn", { name: p.name })
            : t("peers.agents.allowOff")
        }
      />
    </div>
  );
}

function PeerSwitch({
  id,
  data,
  checked,
  onChange,
  label,
  detail,
}: {
  id: string;
  data: string;
  checked: boolean;
  onChange: (on: boolean) => void;
  label: string;
  detail: string;
}) {
  return (
    <div className="flex min-w-0 items-start gap-3" data-share-switch={data}>
      <Switch
        id={id}
        className="mt-0.5"
        checked={checked}
        onCheckedChange={onChange}
      />
      <label htmlFor={id} className="grid min-w-0 gap-0.5">
        <span className="text-ui text-secondary">{label}</span>
        <span className="break-words text-caption text-subtle [overflow-wrap:anywhere]">
          {detail}
        </span>
      </label>
    </div>
  );
}

// PeerActivity is what a paired AgentBox spent and did here, the newest
// first, with when (internal/daemon/shareactivity.go).
function PeerActivity({ peer }: { peer: T.SharePeer }) {
  const t = useT();
  const [limit, setLimit] = useState(8);
  const acts = useQuery({
    queryKey: ["shareActivity", peer.id],
    queryFn: () => api.sharePeerActivity(peer.id, 100),
  });
  const all = acts.data ?? [];
  const shown = all.slice(0, limit);
  return (
    <div className="grid min-w-0 gap-2" data-share-activity={peer.id}>
      <p
        className="break-words text-caption text-subtle [overflow-wrap:anywhere]"
        data-share-usage
      >
        {t("peers.usage", {
          tokens: formatTokens(peer.usage?.tokens ?? 0),
          minutes: peer.usage?.agentMinutes ?? 0,
        })}
      </p>
      {all.length === 0 ? (
        <p className="text-caption text-faint">{t("peers.activityEmpty")}</p>
      ) : (
        <ul className="grid min-w-0 gap-1 border-l border-line-faint pl-3">
          {shown.map((a) => (
            <li
              key={a.id}
              className="flex min-w-0 items-baseline gap-2 text-caption"
              data-share-act={a.kind}
            >
              <span className="shrink-0 whitespace-nowrap tabular-nums text-faint">
                {formatDateTime(new Date(a.at))}
              </span>
              <span className="min-w-0 break-words text-secondary [overflow-wrap:anywhere]">
                {activityText(a)}
                {a.project && (
                  <span className="text-subtle"> · {a.project}</span>
                )}
              </span>
            </li>
          ))}
        </ul>
      )}
      {all.length > limit && (
        <div>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => setLimit((n) => n + 20)}
          >
            {t("peers.activityMore")}
          </Button>
        </div>
      )}
    </div>
  );
}

// activityText says what a peer did, in the app's language.
function activityText(a: T.ShareActivity): string {
  const agent = a.agent ?? "";
  switch (a.kind) {
    case "create-agent":
      return a.detail === "chat"
        ? t("peers.did.create-agent-chat", { agent })
        : t("peers.did.create-agent", { agent });
    case "start-agent":
      return t("peers.did.start-agent", { agent });
    case "stop-agent":
      return t("peers.did.stop-agent", { agent });
    case "remove-agent":
      return t("peers.did.remove-agent", { agent });
    case "message":
      return t("peers.did.message");
    case "prompt":
      return t("peers.did.prompt", { agent });
    case "answer":
      return t("peers.did.answer", { agent });
    case "merge":
      return agent
        ? t("peers.did.merge", { agent })
        : t("peers.did.merge-pr", { number: a.detail ?? "" });
    case "review":
      return t("peers.did.review", { agent });
    case "open-desktop":
      return t("peers.did.open-desktop", { agent });
    case "open-terminal":
      return t("peers.did.open-terminal", { agent });
  }
  return t("peers.did.other", { kind: a.kind });
}

// RemoteLeads picks which of this AgentBox's projects the leads of a
// remote's projects may message (message_project): none until chosen.
function RemoteLeads({ remote: r }: { remote: T.ShareRemote }) {
  const t = useT();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const local = (projects.data ?? []).filter((x) => !x.remote);
  const open = r.leadProjects ?? [];
  const update = useMutation({
    mutationFn: (leadProjects: string[]) =>
      api.updateShareRemote(r.id, { leadProjects }),
    onSuccess: () =>
      void queryClient.invalidateQueries({ queryKey: ["share"] }),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const toggle = (name: string) =>
    update.mutate(
      open.includes(name) ? open.filter((x) => x !== name) : [...open, name],
    );
  const chip = (on: boolean) =>
    cn(
      "rounded-full border px-2.5 py-0.5 text-caption transition-colors disabled:opacity-60",
      on
        ? "border-brand-400/50 bg-brand-500/15 text-primary"
        : "border-line bg-surface-raised text-subtle hover:text-secondary",
    );
  // The projects show only while choosing: with many, the chips would bury
  // the rest of the row.
  const [choosing, setChoosing] = useState(false);
  if (local.length === 0) return null;
  const names = local
    .filter((x) => open.includes(x.name))
    .map((x) => x.displayName || x.name);
  return (
    <div className="grid min-w-0 gap-1.5 sm:pl-11" data-share-remote-leads>
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 text-caption">
        <span className="text-subtle">{t("peers.leadsMay")}</span>
        <span
          className={cn(
            "min-w-0 flex-1 basis-32 break-words",
            names.length > 0 ? "text-secondary" : "text-faint",
          )}
          data-share-leads-summary
        >
          {names.length > 0 ? names.join(", ") : t("share.leads.none")}
        </span>
        <Button
          size="sm"
          variant="ghost"
          className="h-7 shrink-0 px-2"
          aria-expanded={choosing}
          data-share-leads-choose
          onClick={() => setChoosing((on) => !on)}
        >
          {choosing ? t("share.leads.done") : t("share.leads.choose")}
        </Button>
      </div>
      {choosing && (
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          {local.map((x) => (
            <button
              key={x.name}
              type="button"
              aria-pressed={open.includes(x.name)}
              data-share-lead-project={x.name}
              disabled={update.isPending}
              className={chip(open.includes(x.name))}
              onClick={() => toggle(x.name)}
            >
              {x.displayName || x.name}
            </button>
          ))}
        </div>
      )}
      {choosing && open.length === 0 && (
        <p className="text-caption text-subtle">{t("peers.leadsNone")}</p>
      )}
    </div>
  );
}

// ShareRemotes is what other AgentBoxes share with this one: the projects in
// the sidebar under Remote, by whose they are.
function ShareRemotes() {
  const t = useT();
  const share = useShare();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const forget = useMutation({
    mutationFn: (id: string) => api.removeShareRemote(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["share"] });
      void queryClient.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const remotes = share.data?.remotes ?? [];
  // What to sync with, once asked: one AgentBox, or all of them ([]).
  const [syncWith, setSyncWith] = useState<string[] | null>(null);
  if (!share.data) return null;
  return (
    <Panel data-share-remotes>
      <Direction
        out={false}
        aside={
          remotes.length > 1 && (
            <Button
              size="sm"
              variant="ghost"
              className="h-7 shrink-0"
              data-share-sync-all
              onClick={() => setSyncWith([])}
            >
              <RefreshCw />
              {t("peers.sync.all")}
            </Button>
          )
        }
      >
        {t("share.direction.in")}
      </Direction>
      {remotes.length === 0 ? (
        <EmptyList
          data="remotes"
          title={t("share.remotes.emptyTitle")}
          text={t("share.remotes.empty")}
        />
      ) : (
        <ul className="divide-y divide-line-faint" data-share-remote-list>
          {remotes.map((r) => {
            const names = (projects.data ?? [])
              .filter((x) => x.remote?.id === r.id)
              .map((x) => x.displayName || x.name);
            return (
              <li
                key={r.id}
                className="grid min-w-0 gap-2 px-5 py-3"
                data-share-remote={r.id}
              >
                <div className="flex min-w-0 flex-wrap items-start gap-x-4 gap-y-2">
                  <div className="flex min-w-0 flex-1 basis-64 items-start gap-3">
                    <span className="relative flex size-8 shrink-0 items-center justify-center rounded-lg bg-surface text-subtle">
                      <Monitor className="size-4" />
                      <span
                        className={cn(
                          "absolute -bottom-0.5 -right-0.5 size-2.5 rounded-full",
                          r.error ? "bg-rose-500" : "bg-emerald-400",
                        )}
                      />
                    </span>
                    <div className="grid min-w-0 flex-1 gap-0.5">
                      <p className="flex min-w-0 items-baseline gap-2">
                        <span className="truncate text-ui font-medium text-primary">
                          {r.name}
                        </span>
                        <span className="shrink-0 text-caption text-subtle">
                          {t("peers.remoteProjects", { count: r.projects })}
                        </span>
                      </p>
                      {names.length > 0 && (
                        <p className="truncate text-caption text-secondary">
                          {names.join(", ")}
                        </p>
                      )}
                      {r.error ? (
                        <SettingNote tone="error">{r.error}</SettingNote>
                      ) : (
                        <p
                          className="break-words text-caption text-subtle [overflow-wrap:anywhere]"
                          data-share-remote-machine={r.machine || undefined}
                        >
                          {r.machine
                            ? t("peers.machineOn", { name: r.name })
                            : t("peers.machineOff", {
                                name: r.name,
                                why:
                                  r.machineError ||
                                  t("peers.machineConnecting"),
                              })}
                        </p>
                      )}
                    </div>
                  </div>
                  <AccessSelect
                    label={t("share.access.yours")}
                    value={remoteAccessLevel(r)}
                    data="in"
                    note={t("share.access.setBy", { name: r.name })}
                  />
                </div>
                <div className="flex flex-wrap gap-2 sm:pl-11">
                  <Button
                    size="sm"
                    variant="secondary"
                    className="shrink-0"
                    data-share-sync-button
                    title={t("peers.sync.help")}
                    onClick={() => setSyncWith([r.id])}
                  >
                    <RefreshCw />
                    {t("peers.sync.button")}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    className="shrink-0"
                    disabled={forget.isPending}
                    onClick={() => forget.mutate(r.id)}
                  >
                    {t("peers.forget")}
                  </Button>
                </div>
                <RemoteLeads remote={r} />
              </li>
            );
          })}
        </ul>
      )}
      {syncWith && (
        <SyncDialog
          remotes={syncWith.length > 0 ? syncWith : undefined}
          onClose={() => setSyncWith(null)}
        />
      )}
    </Panel>
  );
}

// ShareSelf is this AgentBox's side of it: what it is called, and how many
// agents each peer may run here unless its card says otherwise.
function ShareSelf() {
  const t = useT();
  const share = useShare();
  const queryClient = useQueryClient();
  const st = share.data;
  const [name, setName] = useState<string | null>(null);
  const save = useMutation({
    mutationFn: (req: T.UpdateShareRequest) => api.updateShare(req),
    onSuccess: (next) => queryClient.setQueryData(["share"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  // The default slots save once typing stops, or on leaving the field or
  // Enter; emptied, or anything but 0 to 64, saves nothing and goes back to
  // what is saved on leaving.
  const [slots, setSlots] = useState<string | null>(null);
  const slotsTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(slotsTimer.current), []);
  const saveSlots = (text: string): boolean => {
    clearTimeout(slotsTimer.current);
    const n = parseSlots(text);
    if (n === null || n === st?.slots) return false;
    save.mutate(
      { slots: n },
      { onSettled: () => setSlots((cur) => (cur === text ? null : cur)) },
    );
    return true;
  };
  if (!st) return null;
  return (
    <Panel data-share-self>
      <div className="grid gap-3 px-5 py-4 sm:grid-cols-2">
        <Field label={t("peers.nameLabel")} htmlFor="share-name">
          <Input
            id="share-name"
            data-share-name
            placeholder={t("peers.namePlaceholder")}
            value={name ?? st.name}
            onChange={(e) => setName(e.target.value)}
            onBlur={() => {
              if (name !== null && name !== st.name) save.mutate({ name });
              setName(null);
            }}
          />
        </Field>
        <Field
          label={t("peers.slotsLabel")}
          htmlFor="share-slots"
          hint={t("peers.slotsDetails")}
        >
          <Input
            id="share-slots"
            data-share-slots
            type="number"
            min={0}
            max={maxShareSlots}
            value={slots ?? String(st.slots)}
            onChange={(e) => {
              const text = e.target.value;
              setSlots(text);
              clearTimeout(slotsTimer.current);
              slotsTimer.current = setTimeout(() => saveSlots(text), 800);
            }}
            onBlur={() => {
              if (slots === null || !saveSlots(slots)) setSlots(null);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") e.currentTarget.blur();
            }}
          />
        </Field>
      </div>
    </Panel>
  );
}
