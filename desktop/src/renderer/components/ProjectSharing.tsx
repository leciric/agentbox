import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, Monitor, Share2, UserPlus } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import type * as T from "../../shared/api";
import { api } from "../lib/api";
import { t, useT } from "../lib/i18n";
import { projectLabel } from "../lib/projectName";
import { reached } from "../lib/sharePeers";
import { cn, errorMessage } from "../lib/utils";
import {
  AccessSelect,
  PairingLink,
  PeerActivity,
  PeerPermissions,
  StatusDot,
  statusText,
  useShare,
  usePeerUpdate,
} from "./ShareSettings";
import { Button } from "./ui/button";
import { Panel } from "./ui/card";
import { Select, SelectOption } from "./ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";

// Settings → Sharing in a project: the people (paired AgentBoxes, by the name
// their owner gave them) this project is shared with. It is the per-project
// view of the same pairing underneath (internal/daemon/sharepeers.go): a
// person is a paired AgentBox that reaches the project, adding one puts the
// project in its list, removing one takes it out. Access is the paired
// AgentBox's own (one select for everything it reaches), so the row says when
// it covers more than this project.

// projectsWithout is the projects a peer keeps once name is taken from what it
// reaches: with allProjects, every other project kept here, as a list.
function projectsWithout(
  peer: T.SharePeer,
  local: T.Project[],
  name: string,
): string[] {
  return reached(peer, local).filter((n) => n !== name);
}

export function projectSharingGroup(project: T.Project) {
  return {
    id: "sharing",
    title: t("projectSharing.title"),
    description: t("projectSharing.description", {
      name: projectLabel(project),
    }),
    cards: true,
    entries: [
      {
        id: "sharing",
        label: t("projectSharing.title"),
        description: t("projectSharing.description", {
          name: projectLabel(project),
        }),
        keywords: t("projectSharing.keywords"),
        render: () => <ProjectSharing project={project} />,
      },
    ],
  };
}

export function ProjectSharing({ project }: { project: T.Project }) {
  const t = useT();
  const share = useShare();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const local = (projects.data ?? []).filter((x) => !x.remote);
  const lanOn = !!useQuery({ queryKey: ["lan"], queryFn: api.lan }).data
    ?.enabled;
  const [pairing, setPairing] = useState<T.SharePairing | null>(null);
  const pair = useMutation({
    mutationFn: api.pairShare,
    onSuccess: setPairing,
    onError: (err) =>
      toast.error(t("peers.pairFailed"), { description: errorMessage(err) }),
  });
  const save = useMutation({
    mutationFn: (v: { peer: T.SharePeer; projects: string[]; done: string }) =>
      api.updateSharePeer(v.peer.id, {
        allProjects: false,
        projects: v.projects,
      }),
    onSuccess: (_r, v) => toast(v.done),
    onError: (err) => toast.error(errorMessage(err)),
    onSettled: () =>
      void queryClient.invalidateQueries({ queryKey: ["share"] }),
  });
  const peers = share.data?.peers;
  const add = (peer: T.SharePeer) =>
    save.mutate({
      peer,
      projects: [...reached(peer, local), project.name],
      done: t("projectSharing.addedToast", { name: peer.name }),
    });
  // Someone paired through the link just made joins this project at once.
  const before = useRef<string[] | null>(null);
  useEffect(() => {
    if (!peers) return;
    const had = before.current;
    before.current = peers.map((p) => p.id);
    if (!had || !pairing) return;
    const fresh = peers.find((p) => !had.includes(p.id));
    if (fresh) {
      setPairing(null);
      add(fresh);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [peers, pairing]);
  if (!share.data) return null;
  const st = share.data;
  // An AgentBox that never paired answers with no list at all (a nil slice).
  const all = st.peers ?? [];
  const people = all.filter((p) =>
    reached(p, local).includes(project.name),
  );
  const others = all.filter((p) => !people.includes(p));
  return (
    <Panel data-project-sharing>
      {people.length === 0 ? (
        <div
          className="grid justify-items-center gap-1 px-5 pb-6 pt-6 text-center"
          data-sharing-empty
        >
          <span className="mb-1 flex size-9 items-center justify-center rounded-xl bg-surface text-subtle">
            <Monitor className="size-4" />
          </span>
          <p className="text-ui font-medium text-secondary">
            {t("projectSharing.emptyTitle")}
          </p>
          <p className="max-w-sm text-caption text-subtle">
            {t("projectSharing.emptyText")}
          </p>
        </div>
      ) : (
        <ul className="divide-y divide-line-faint" data-sharing-list>
          {people.map((p) => (
            <Person
              key={p.id}
              peer={p}
              local={local}
              slots={st.slots}
              onRemove={() =>
                save.mutate({
                  peer: p,
                  projects: projectsWithout(p, local, project.name),
                  done: t("projectSharing.removedToast", { name: p.name }),
                })
              }
            />
          ))}
        </ul>
      )}
      <div
        className="grid min-w-0 gap-3 border-t border-line-faint px-5 py-4"
        data-sharing-add
      >
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {others.length > 0 && (
            <Select
              aria-label={t("projectSharing.addPaired")}
              className="h-8 w-64 max-w-full"
              value=""
              placeholder={t("projectSharing.addPaired")}
              onChange={(id) => {
                const peer = others.find((x) => x.id === id);
                if (peer) add(peer);
              }}
            >
              {others.map((p) => (
                <SelectOption key={p.id} value={p.id}>
                  {p.name}
                </SelectOption>
              ))}
            </Select>
          )}
          {!pairing && (
            <Button
              size="sm"
              variant="secondary"
              data-sharing-invite
              disabled={!st.ready || pair.isPending}
              onClick={() => pair.mutate()}
            >
              <UserPlus className="size-3.5" /> {t("projectSharing.invite")}
            </Button>
          )}
        </div>
        {pairing && (
          <PairingLink pairing={pairing} onDone={() => setPairing(null)} />
        )}
        {!st.ready && (
          <p className="text-caption text-subtle">
            {lanOn
              ? t("peers.noAddress", { error: st.error ?? "" })
              : t("peers.phonesOff")}
          </p>
        )}
        <p className="flex items-start gap-1.5 text-caption text-faint">
          <Share2 className="mt-0.5 size-3 shrink-0" />
          {t("projectSharing.inviteHint")}
        </p>
      </div>
    </Panel>
  );
}

function Person({
  peer: p,
  local,
  slots,
  onRemove,
}: {
  peer: T.SharePeer;
  local: T.Project[];
  slots: number;
  onRemove: () => void;
}) {
  const t = useT();
  const update = usePeerUpdate(p.id);
  const [open, setOpen] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const queryClient = useQueryClient();
  const unpair = useMutation({
    mutationFn: () => api.removeSharePeer(p.id),
    onSuccess: () => {
      toast(t("peers.unpairedToast", { name: p.name }));
      void queryClient.invalidateQueries({ queryKey: ["share"] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const count = reached(p, local).length;
  return (
    <li className="min-w-0" data-sharing-person={p.id}>
      <div className="flex min-w-0 flex-wrap items-start gap-x-4 gap-y-2 px-5 py-3">
        <div className="flex min-w-0 flex-1 basis-64 items-center gap-3">
          <span className="relative flex size-8 shrink-0 items-center justify-center rounded-lg bg-surface text-subtle">
            <Monitor className="size-4" />
            <StatusDot peer={p} />
          </span>
          <span className="grid min-w-0 flex-1 gap-0.5">
            <span className="truncate text-ui font-medium text-primary">
              {p.name}
            </span>
            <span className="truncate text-caption text-subtle">
              {statusText(p)}
              {count > 1 &&
                ` · ${t("projectSharing.alsoReaches", { n: count - 1 })}`}
            </span>
          </span>
        </div>
        <AccessSelect
          label={t("share.access.theirs")}
          value={p.access || "full"}
          data="out"
          note={
            count > 1
              ? t("projectSharing.accessAll", { name: p.name })
              : undefined
          }
          onChange={(access) => update.mutate({ access })}
        />
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-2 px-5 pb-3 sm:pl-16">
        <Button
          size="sm"
          variant="ghost"
          className="h-7 px-2"
          aria-expanded={open}
          data-sharing-more
          onClick={() => setOpen((v) => !v)}
        >
          <ChevronDown
            className={cn("size-3.5 transition-transform", open && "rotate-180")}
          />
          {t("projectSharing.more")}
        </Button>
        <Button
          size="sm"
          variant="ghost"
          className="h-7 px-2"
          data-sharing-remove
          onClick={onRemove}
        >
          {t("common.remove")}
        </Button>
      </div>
      {open && (
        <div className="grid min-w-0 gap-3 px-5 pb-4 sm:pl-16">
          <Tabs defaultValue="permissions" className="grid min-w-0 gap-3">
            <TabsList className="justify-self-start">
              <TabsTrigger value="permissions">
                {t("share.tab.permissions")}
              </TabsTrigger>
              <TabsTrigger value="activity">
                {t("share.tab.activity")}
              </TabsTrigger>
            </TabsList>
            <TabsContent value="permissions" className="min-w-0">
              <PeerPermissions peer={p} slots={slots} />
            </TabsContent>
            <TabsContent value="activity" className="min-w-0">
              <PeerActivity peer={p} />
            </TabsContent>
          </Tabs>
          <div className="flex min-w-0 flex-wrap items-center gap-2 border-t border-line-faint pt-3">
            <p className="min-w-0 flex-1 text-caption text-faint">
              {t("projectSharing.unpairHint", { name: p.name })}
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
                  disabled={unpair.isPending}
                  onClick={() => unpair.mutate()}
                >
                  {t("defaults.phone.unpair")}
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => setConfirm(false)}
                >
                  {t("common.cancel")}
                </Button>
              </div>
            ) : (
              <Button
                size="sm"
                variant="danger"
                data-share-unpair
                onClick={() => setConfirm(true)}
              >
                {t("defaults.phone.unpair")}
              </Button>
            )}
          </div>
        </div>
      )}
    </li>
  );
}
