import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { approvalHeading } from '../../lib/approval';
import { noteTyping } from '../../lib/here';
import { displayName } from '../../lib/agentName';
import {
  ArrowRight,
  ArrowUp,
  Brain,
  Building2,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  CircleStop,
  Cpu,
  SlidersHorizontal,
  File,
  Bot,
  FolderGit2,
  Gauge,
  Hourglass,
  ListTodo,
  MessageSquarePlus,
  LoaderCircle,
  Lock,
  LockOpen,
  LogIn,
  Moon,
  PencilLine,
  PencilRuler,
  Mic,
  Paperclip,
  Play,
  Plug,
  Search,
  ShieldAlert,
  Sparkles,
  SquareArrowOutUpRight,
  type LucideIcon,
} from 'lucide-react';
import { Fragment, use, useEffect, useLayoutEffect, useMemo, useRef, useState, type ClipboardEvent, type ComponentType, type DragEvent, type KeyboardEvent, type ReactNode, type SyntheticEvent } from 'react';
import { toast } from 'sonner';
import type * as T from '../../../shared/api';
import { ChatAsideAway, ChatOptionPlan } from '../../../shared/api';
import { api, isHomeChat, isProjectChat, sessionOfRef } from '../../lib/api';
import { chooseSession, topicFrom } from '../../lib/sessions';
import { composerSkills, searchSkills, skillMentionAt, withOrgSkills, type ComposerSkill } from '../../lib/skills';
import { SkillTile } from '../SkillsPanel';
import { chatTool, contextBadge, contextHint, currentPlan, forgetThread, formatTokens, isMessage, lastOwnMessage, pendingPermissions, toolOf, toolsReload } from '../../lib/chat';
import { choiceName, currentFirst, groupChoices, isRecommended, matchesQuery, searchThreshold, unavailableValue } from '../../lib/modelChoices';
import { FileLinks } from '../files/FilePanel';
import { mentionAt, matchAgents, matchFiles, matchProjects, mentionLimit, type MentionItem } from '../../lib/mentions';
import { onComposerFocus, requestSessionFocus, takeComposerFocus } from '../../lib/newTask';
import { composeEvent, draftAttachmentsLoaded, getDraft, getDraftAttachments, setDraft, setDraftAttachments } from '../../lib/drafts';
import { formatTime, t as translate, useLanguage, useT, type MessageKey } from '../../lib/i18n';
import { PhoneMode, useDictation } from '../../lib/useDictation';
import { accountTools, roomiest } from '../../lib/leadRunner';
import { useNow } from '../../lib/useNow';
import { useReviewCardShown } from '../v2/ReviewV2';
import { previewUrl } from '../../lib/chatImages';
import { droppedFiles, isElement, isFile, pastedFiles, prepareAttachment, room, uploads, type Pending } from '../../lib/chatFiles';
import { splitPicked, takePicks, useWaitingPicks, withPicks } from '../../lib/picks';
import { sendMessage, unsentEvent, useSending } from '../../lib/sending';
import { keptAway } from '../../lib/outbox';
import { atTarget, targetsOf } from '../../../shared/messageTarget';
import { RunOnChip } from './RunOnChip';
import { chooseRunOn, sentRunOn, useChosenRunOn } from '../../lib/runOn';
import { ModelByName } from '../ModelByName';
import { cn, errorMessage } from '../../lib/utils';
import { aiLabel, ToolMark } from '../state';
import { Menu, MenuContent, MenuItem, MenuLabel, MenuSeparator, MenuSub, MenuTrigger } from '../ui/menu';
import { Tip } from '../ui/tooltip';
import { DiffView, relativePath } from './ChangedFiles';
import { PermissionActions } from './PermissionActions';
import { FileChip } from './Files';
import { ImageThumb } from './Images';
import { PickChip } from './PickChip';
import { SecretApproval } from './SecretApproval';
import { NextTool, RunnerItems, useRunner, type Runner } from './RunnerPicker';
import { openSettingsSection } from '../SettingsPage';


// asleep is set while the agent's machine is stopped or paused: the composer
// says so, with the button that starts it, and a message sent wakes it.
export function Composer({
  agent,
  thread,
  disabled,
  asleep,
  onSent,
}: {
  agent: T.Agent;
  thread?: T.ChatThread;
  disabled: boolean;
  asleep?: { state: 'stopped' | 'paused'; starting: boolean; onStart: () => void };
  onSent: () => void;
}) {
  const t = useT();
  // The review card carries the wake button itself while it shows.
  const reviewCard = useReviewCardShown(agent);
  const fileLinks = use(FileLinks);
  const [text, setText] = useState(() => getDraft(agent.ref));
  const [dismissed, setDismissed] = useState<string | null>(null);
  const [highlighted, setHighlighted] = useState(0);
  const [cursor, setCursor] = useState(0);
  const [mentionDismissed, setMentionDismissed] = useState<string | null>(null);
  const [mentionHighlighted, setMentionHighlighted] = useState(0);
  const [dollarDismissed, setDollarDismissed] = useState<string | null>(null);
  const [dollarHighlighted, setDollarHighlighted] = useState(0);
  const [images, setImages] = useState<Pending[]>(() => getDraftAttachments(agent.ref));
  const [dragging, setDragging] = useState(false);
  const area = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const pendingCursor = useRef<number | null>(null);
  // Speak to type, on the phone only: the speech lands in the text as it is
  // heard, at the cursor, and is never sent by itself.
  const dictation = useDictation({
    language: useLanguage(),
    current: () => ({ text: area.current?.value ?? '', start: area.current?.selectionStart ?? 0, end: area.current?.selectionEnd ?? 0 }),
    onText: (next, at) => {
      pendingCursor.current = at;
      setText(next);
    },
    onRefused: () => toast.error(t('chat.composer.micDenied')),
    onNoMic: () => toast.error(t('chat.composer.micMissing')),
    onSetup: () =>
      toast(t('chat.composer.micSetup'), {
        action: { label: t('chat.composer.micSetupAction'), onClick: () => openSettingsSection('speech') },
      }),
    onFailed: (message) => toast.error(t('chat.composer.micFailed', { message })),
  });
  const session = thread?.session;
  const busy = !!session?.turnStartedAt;
  const requests = thread ? pendingPermissions(thread) : [];
  const plan = thread ? currentPlan(thread) : undefined;
  // The tool the next turn runs on: a lead's is the one picked for it, not
  // the Claude Code it is handed to ChatTab as (leadAgentFrom).
  const ai = chatTool(agent, session);
  const tool = aiLabel(ai);

  // A message goes to the chat it is written in. In a project's chat, one that
  // starts with "@agent-31 " goes to that agent instead (shared/messageTarget.ts),
  // and starts no turn of the lead's.
  const leadChat = isProjectChat(agent.ref) && !isHomeChat(agent.ref);
  const allAgents = useQuery({ queryKey: ['agents'], queryFn: api.agents, enabled: leadChat });
  const agentNames = useMemo(() => (leadChat ? targetsOf(allAgents.data ?? [], agent.project, undefined).others.map((a) => a.name) : []), [leadChat, allAgents.data, agent.project]);
  const at = leadChat ? atTarget(text, agentNames) : undefined;
  const sendTo = at?.to;
  // In a project another AgentBox shares with this one: where the agents its
  // lead makes for you run (RunOnChip), sent with each message to the lead.
  const projectList = useQuery({ queryKey: ['projects'], queryFn: api.projects, enabled: leadChat });
  const sharedBy = leadChat ? projectList.data?.find((p) => p.name === agent.project)?.remote : undefined;
  const runOnInfo = useQuery({ queryKey: ['runOn', agent.project], queryFn: () => api.shareRunOn(agent.project), enabled: !!sharedBy, refetchInterval: 30_000 });
  const chosenRunOn = useChosenRunOn(agent.ref);
  // A project chat idle long enough for its prompt cache to be about to
  // expire asks before the next message re-sends it all. A message written
  // while it asks is held here until you choose; a turn running, or the card
  // going away without a choice, puts it back in the composer.
  const projectChat = isProjectChat(agent.ref);
  const cache = useQuery({ queryKey: ['chatCache', agent.ref], queryFn: () => api.chatCache(agent.ref), enabled: projectChat });
  const cacheCard = projectChat && cache.data?.due && !busy && !disabled && !sendTo ? cache.data : undefined;
  const [held, setHeld] = useState<{ text: string; images: Pending[] } | null>(null);
  useEffect(() => {
    if (!held || cacheCard) return;
    setText((current) => current || held.text);
    setImages((current) => (current.length ? current : held.images));
    setHeld(null);
  }, [held, cacheCard]);

  // A message shows in the chat the moment it's sent, the turn it starts
  // already working (lib/sending.ts); one that doesn't go stays there, marked,
  // to send again or take back into the composer.
  const queryClient = useQueryClient();
  const sending = useSending(agent.ref);
  const inFlight = sending.some((s) => !s.error);
  // What a message sent while the agent works is (the side responder):
  // Ask is answered by AgentBox from what it knows, Tell goes to the agent,
  // and Auto lets AgentBox decide, an instruction when unsure. Between turns a
  // message starts the next one, so the choice only shows while one runs.
  const [intent, setIntent] = useState<Intent>('auto');
  useEffect(() => {
    if (!busy) setIntent('auto');
  }, [busy]);
  const send = (message: { text: string; images: Pending[]; intent?: Intent }, to?: { to: string }) => {
    const { images, files } = uploads(message.images, !session?.noImages);
    const text = withPicks(message.text, message.images.filter(isElement));
    dictation.stop();
    setText('');
    setImages([]);
    setIntent('auto');
    onSent();
    if (to) {
      // The agent's chat takes it; the lead's keeps a notice, and no turn.
      void sendMessage(agent.ref, { text: text.trim(), attachments: message.images, after: thread?.items.at(-1)?.id, to: to.to }, () => api.sendChat(agent.ref, text, images, files, to).then((item) => keptAway(queryClient, item)));
      return;
    }
    // The rail and the sidebar show it working now too; the session's own
    // state replaces this as it arrives, or a send that failed reads it again.
    const project = agent.ref.split('/')[0];
    const was = {
      agent: queryClient.getQueryData<T.Agent[]>(['agents'])?.find((a) => a.ref === agent.ref)?.chat,
      chat: queryClient.getQueryData<T.ProjectChat>(['projectChat', project])?.chat,
    };
    queryClient.setQueryData<T.Agent[]>(['agents'], (list) => list?.map((a) => (a.ref === agent.ref && a.chat !== 'running' ? { ...a, chat: 'running' } : a)));
    queryClient.setQueryData<T.ProjectChat>(['projectChat', project], (info) => (info && info.ref === agent.ref ? { ...info, chat: 'running' } : info));
    const runOn = { ...(sharedBy ? { runOn: sentRunOn(chosenRunOn, runOnInfo.data?.here) } : {}), ...(message.intent && message.intent !== 'auto' ? { intent: message.intent } : {}) };
    void sendMessage(agent.ref, { text: text.trim(), attachments: message.images, after: thread?.items.at(-1)?.id }, () =>
      api.sendChat(agent.ref, text, images, files, runOn).then((item) => keptAway(queryClient, item)),
    ).then((sent) => {
      if (sent && sent.delivery !== ChatAsideAway) return;
      // Kept for a shared project's owner that is away, it starts nothing
      // yet: back to what they said, which the owner can't be asked now.
      if (sent) {
        queryClient.setQueryData<T.Agent[]>(['agents'], (list) => list?.map((a) => (a.ref === agent.ref && a.chat === 'running' && was.agent ? { ...a, chat: was.agent } : a)));
        queryClient.setQueryData<T.ProjectChat>(['projectChat', project], (info) => (info && info.ref === agent.ref && info.chat === 'running' && was.chat ? { ...info, chat: was.chat } : info));
        return;
      }
      void queryClient.invalidateQueries({ queryKey: ['agents'] });
      void queryClient.invalidateQueries({ queryKey: ['projectChat', project] });
    });
  };
  // Send again's way back in: what didn't go, into the composer, unless
  // something new was written there since.
  useEffect(() => {
    const back = (e: Event) => {
      const { ref, text: was, attachments } = (e as CustomEvent<{ ref: string; text: string; attachments: Pending[] }>).detail;
      if (ref !== agent.ref) return;
      setText((current) => current || was);
      setImages((current) => (current.length ? current : attachments));
      area.current?.focus();
    };
    window.addEventListener(unsentEvent, back);
    return () => window.removeEventListener(unsentEvent, back);
  }, [agent.ref]);

  // Elements picked in a browser whose chat this is (picks.ts) join what
  // waits here, as they arrive or when the composer comes back into view.
  const arriving = useWaitingPicks(agent.ref);
  useEffect(() => {
    if (!arriving.length) return;
    let next = images;
    for (const pick of takePicks(agent.ref)) {
      const full = room(next, pick);
      if (full) toast.error(full);
      else next = [...next, pick];
    }
    setImages(next);
    area.current?.focus();
  }, [arriving, agent.ref, images]);

  // A Claude Code chat with no login anywhere can't start: say so before the
  // message is sent, with the way to log in, rather than after it fails
  // (agent.resolveClaudeAccount). The draft stays where it is.
  const auth = useQuery({
    queryKey: ['auth'],
    queryFn: api.auth,
    enabled: ai === 'claude',
    refetchInterval: (q) => (q.state.data && q.state.data.claudeAccounts.length === 0 ? 5_000 : false),
  });
  // A project another AgentBox shares runs its chat on that AgentBox's
  // accounts, not this one's: being signed out here doesn't stop it.
  const remote = agent.project.includes('~');
  const signedOut = !remote && ai === 'claude' && auth.data !== undefined && auth.data.claudeAccounts.length === 0;

  // Pictures go to the AI tool as ACP image blocks, which only an adapter that
  // said promptCapabilities.image takes; for one that didn't, they go as
  // files, like anything else: the daemon puts those where the tool can open
  // them. Before any adapter of this tool has started there's nothing to go
  // on, and pictures are sent as pictures.
  const noAttach = disabled ? t('chat.composer.startToChat', { name: agent.name }) : undefined;
  const attach = async (files: File[]) => {
    if (noAttach) {
      toast.error(noAttach);
      return;
    }
    if (files.length === 0) {
      toast.error(t('chat.composer.nothingAttached'));
      return;
    }
    let waiting = images;
    for (const file of files) {
      try {
        const next = await prepareAttachment(file, !session?.noImages);
        const full = room(waiting, next);
        if (full) {
          toast.error(full);
          continue;
        }
        waiting = [...waiting, next];
        setImages((current) => (room(current, next) ? current : [...current, next]));
      } catch (err) {
        toast.error(errorMessage(err));
      }
    }
  };
  // The file dialog can close having picked a file and still hand the page
  // nothing, no change and no cancel (the v2 UX audit's finding 14: typing a
  // path with Ctrl+L, Enter, and no chip). The window gets its focus back as
  // the dialog closes: if neither event follows soon after, say so, rather
  // than leave the composer as though nothing had been tried.
  const choosing = useRef(false);
  useEffect(() => {
    const el = picker.current;
    const cancelled = () => (choosing.current = false);
    el?.addEventListener('cancel', cancelled);
    return () => el?.removeEventListener('cancel', cancelled);
  }, []);
  const choose = () => {
    choosing.current = true;
    const back = () => {
      removeEventListener('focus', back);
      setTimeout(() => {
        if (!choosing.current) return;
        choosing.current = false;
        toast.error(t('chat.composer.nothingAttached'), { description: t('chat.composer.nothingAttachedHint') });
      }, 1500);
    };
    addEventListener('focus', back);
    picker.current?.click();
  };
  const onPaste = (event: ClipboardEvent<HTMLTextAreaElement>) => {
    const files = pastedFiles(event.clipboardData);
    if (files.length === 0) return;
    event.preventDefault();
    void attach(files);
  };
  const dragsFiles = (event: DragEvent) => !disabled && Array.from(event.dataTransfer.types).includes('Files');
  const onDragOver = (event: DragEvent<HTMLDivElement>) => {
    if (!dragsFiles(event)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'copy';
    setDragging(true);
  };
  const onDrop = (event: DragEvent<HTMLDivElement>) => {
    setDragging(false);
    if (!dragsFiles(event)) return;
    event.preventDefault();
    const files = droppedFiles(event.dataTransfer);
    if (files.length > 0) void attach(files);
  };
  // Cancelling the turn stops its reply being read aloud too.
  const stop = useMutation({ mutationFn: () => api.cancelChat(agent.ref), onError: (err) => toast.error(errorMessage(err)) });
  const retry = useMutation({ mutationFn: () => api.startChat(agent.ref), onError: (err) => toast.error(errorMessage(err)) });
  const resumeNow = useMutation({ mutationFn: () => api.resumeChat(agent.ref), onError: (err) => toast.error(errorMessage(err)) });
  // A chat stopped on its account's usage limit is offered another account
  // of its tool with room, which carries the turn on there at once.
  const limitRunner = useRunner(agent, session, !!session?.limited && accountTools.includes(session?.tool || agent.ai));
  const spare = session?.limited ? roomiest(limitRunner.choices, limitRunner.tool) : undefined;
  const reloadTools = useMutation({ mutationFn: () => api.reloadChatTools(agent.ref), onError: (err) => toast.error(errorMessage(err)) });

  useEffect(() => {
    setDraft(agent.ref, text);
  }, [agent.ref, text]);

  // What is attached stays with the draft too, and comes back with it: on
  // returning to this chat, or once a restart's are read back.
  useEffect(() => {
    setDraftAttachments(agent.ref, images);
  }, [agent.ref, images]);
  useEffect(() => {
    let live = true;
    void draftAttachmentsLoaded().then(() => {
      if (live) setImages((current) => (current.length ? current : getDraftAttachments(agent.ref)));
    });
    return () => {
      live = false;
    };
  }, [agent.ref]);

  // A chat opened from UI v2's New task, or its sidebar's project, is opened
  // to write in, on screen already or not.
  useEffect(() => {
    const take = () => {
      if (!disabled && takeComposerFocus(agent.ref)) area.current?.focus();
    };
    take();
    return onComposerFocus(take);
  }, [agent.ref, disabled]);

  // Text put here from elsewhere (composeIn), with the cursor where it says.
  useEffect(() => {
    const put = (e: Event) => {
      const { ref, text: next, cursor } = (e as CustomEvent<{ ref: string; text: string; cursor?: number }>).detail;
      if (ref !== agent.ref) return;
      pendingCursor.current = cursor ?? next.length;
      setText(next);
      area.current?.focus();
    };
    window.addEventListener(composeEvent, put);
    return () => window.removeEventListener(composeEvent, put);
  }, [agent.ref]);

  useLayoutEffect(() => {
    const el = area.current;
    if (!el) return;
    el.style.height = '0px';
    el.style.height = `${Math.min(el.scrollHeight, 240)}px`;
    if (pendingCursor.current !== null) {
      el.setSelectionRange(pendingCursor.current, pendingCursor.current);
      setCursor(pendingCursor.current);
      pendingCursor.current = null;
    }
  }, [text]);

  // The skills this chat has (Settings → Skills), which "/" and "$" offer as
  // T3 Code's composer does: a picked skill goes in as $name, and the daemon
  // turns it into what the chat's AI tool runs (internal/chat/skills.go).
  const home = isHomeChat(agent.ref);
  const skillsQuery = useQuery({ queryKey: ['skills', home ? '' : agent.project], queryFn: () => api.skills(home ? undefined : agent.project), staleTime: 15_000 });
  // And, for Claude Code, its Claude organization's (Settings → Skills lists
  // them too), which the daemon installs beside them.
  const orgQuery = useQuery({
    queryKey: ['orgSkills', 'account', agent.claudeAccount],
    queryFn: () => api.orgSkills({ account: agent.claudeAccount }),
    enabled: agent.ai === 'claude',
    staleTime: 60_000,
    retry: false,
  });
  const skills = useMemo(
    () => withOrgSkills(composerSkills(skillsQuery.data, !home), agent.ai === 'claude' ? orgQuery.data : undefined),
    [skillsQuery.data, home, orgQuery.data, agent.ai],
  );

  // Typing "/" lists the chat's skills, then the tool's commands. Claude
  // Code lists skills among its commands too: those show once, as skills.
  const query = /^\/(\S*)$/.exec(text)?.[1];
  const commands = useMemo((): SlashItem[] => {
    if (query === undefined || query === dismissed) return [];
    const found = searchSkills(skills, query, 6);
    const names = new Set(skills.map((s) => s.name));
    const tools = (session?.commands ?? []).filter((c) => !names.has(c.name) && c.name.toLowerCase().includes(query.toLowerCase())).slice(0, Math.max(3, 9 - found.length));
    return [...found.map((skill) => ({ kind: 'skill' as const, skill })), ...tools.map((command) => ({ kind: 'command' as const, command }))];
  }, [query, dismissed, session?.commands, skills]);
  useEffect(() => setHighlighted(0), [query]);

  // Typing "$" anywhere lists the skills alone, for one in mid-sentence.
  const dollar = query === undefined ? skillMentionAt(text, cursor) : undefined;
  const dollarKey = dollar && `${dollar.start}:${dollar.query}`;
  const dollarItems = useMemo(
    () => (dollar === undefined || dollarKey === dollarDismissed ? [] : searchSkills(skills, dollar.query, 8)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [dollarKey, dollarDismissed, skills],
  );
  useEffect(() => setDollarHighlighted(0), [dollarKey]);

  // Typing "@" anywhere lists the worktree's files. mentionKey names the
  // token the cursor sits in, and stays the same while the popup it opened is
  // simply navigated, so an Escape lookup (mentionDismissed) survives that.
  const mention = mentionAt(text, cursor);
  const mentionKey = mention && `${mention.start}:${mention.query}`;
  const mentionQuery = mention?.query;
  const filesQuery = useQuery({ queryKey: ['files', agent.ref], queryFn: () => api.files(agent.ref), enabled: mention !== undefined, staleTime: 4000 });
  const projectsQuery = useQuery({ queryKey: ['projects'], queryFn: api.projects, enabled: mention !== undefined });
  const agentsQuery = useQuery({ queryKey: ['agents'], queryFn: api.agents, enabled: mention !== undefined });
  const mentionItems = useMemo(() => {
    if (mentionQuery === undefined || mentionKey === mentionDismissed) return [];
    const projects = matchProjects(projectsQuery.data ?? [], mentionQuery);
    const agents = matchAgents((agentsQuery.data ?? []).filter((a) => (home || a.project === agent.project) && a.ref !== agent.ref), mentionQuery);
    return [...projects, ...agents, ...matchFiles(filesQuery.data?.files ?? [], mentionQuery, mentionLimit)];
  }, [mentionQuery, mentionKey, mentionDismissed, filesQuery.data, projectsQuery.data, agentsQuery.data, home, agent.project, agent.ref]);
  useEffect(() => setMentionHighlighted(0), [mentionKey]);

  // Sending while the tool works is the point of the placeholder below: the
  // message joins the running turn and the model decides what it's worth.
  const drafted = text.trim() !== '' || images.length > 0;
  const canSend = !disabled && !signedOut && drafted && !held;
  // Enter or Send while signed out can't send: the banner pulses instead, so
  // the click isn't silent. The draft stays.
  const [nudged, setNudged] = useState(false);
  useEffect(() => {
    if (!nudged) return;
    const id = setTimeout(() => setNudged(false), 1200);
    return () => clearTimeout(id);
  }, [nudged]);
  const submit = () => {
    if (signedOut && !disabled) {
      setNudged(true);
      return;
    }
    if (!canSend) return;
    if (at) {
      if (at.text === '' && images.length === 0) return;
      send({ text: at.text, images }, { to: at.to });
      return;
    }
    if (cacheCard) {
      setHeld({ text: text.trim(), images });
      dictation.stop();
      setText('');
      setImages([]);
      return;
    }
    send({ text: text.trim(), images, intent: busy ? intent : 'auto' });
  };
  const pick = (item: SlashItem) => {
    setText(item.kind === 'skill' ? `$${item.skill.name} ` : `/${item.command.name} `);
    area.current?.focus();
  };
  const pickSkill = (skill: ComposerSkill) => {
    if (!dollar) return;
    const insert = `$${skill.name} `;
    pendingCursor.current = dollar.start + insert.length;
    setText(text.slice(0, dollar.start) + insert + text.slice(cursor).replace(/^\s/, ''));
    area.current?.focus();
  };
  const pickMention = (item: MentionItem) => {
    if (!mention) return;
    const insert = `@${item.insert} `;
    pendingCursor.current = mention.start + insert.length;
    setText(text.slice(0, mention.start) + insert + text.slice(cursor));
    area.current?.focus();
  };
  const syncCursor = (event: SyntheticEvent<HTMLTextAreaElement>) => setCursor(event.currentTarget.selectionStart);

  // What was typed of it: the elements it was sent with are picked again.
  const lastMine = splitPicked(lastOwnMessage(thread?.items ?? [])?.text ?? '').text;
  // A chat with nothing in it yet has nothing to follow up on.
  const empty = !!thread && !thread.older && !thread.items.some(isMessage);
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.nativeEvent.isComposing) return;
    if (commands.length > 0) {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        setHighlighted((i) => (i + (event.key === 'ArrowDown' ? 1 : commands.length - 1)) % commands.length);
        return;
      }
      if (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey)) {
        event.preventDefault();
        pick(commands[highlighted]);
        return;
      }
      if (event.key === 'Escape') {
        setDismissed(query ?? null);
        return;
      }
    }
    if (dollarItems.length > 0) {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        setDollarHighlighted((i) => (i + (event.key === 'ArrowDown' ? 1 : dollarItems.length - 1)) % dollarItems.length);
        return;
      }
      if (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey)) {
        event.preventDefault();
        pickSkill(dollarItems[dollarHighlighted]);
        return;
      }
      if (event.key === 'Escape') {
        setDollarDismissed(dollarKey ?? null);
        return;
      }
    }
    if (mentionItems.length > 0) {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        setMentionHighlighted((i) => (i + (event.key === 'ArrowDown' ? 1 : mentionItems.length - 1)) % mentionItems.length);
        return;
      }
      // Ctrl+Enter (⌘↵) opens the file in the panel beside the chat instead.
      const highlighted = mentionItems[mentionHighlighted];
      if (event.key === 'Enter' && (event.ctrlKey || event.metaKey) && fileLinks && highlighted?.kind === 'file') {
        event.preventDefault();
        fileLinks.open(highlighted.insert);
        return;
      }
      if (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey)) {
        event.preventDefault();
        pickMention(highlighted);
        return;
      }
      if (event.key === 'Escape') {
        setMentionDismissed(mentionKey ?? null);
        return;
      }
    }
    // Up in an empty composer brings your last message back, to send again
    // or fix, as a shell's history does.
    if (event.key === 'ArrowUp' && !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey && text === '' && lastMine) {
      event.preventDefault();
      pendingCursor.current = lastMine.length;
      setText(lastMine);
      return;
    }
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      submit();
    }
  };

  const placeholder = disabled
    ? t('chat.composer.startToChat', { name: agent.name })
    : asleep
      ? t('chat.composer.wakeToChat', { state: asleep.state, name: agent.name })
    : held
      ? t('chat.composer.held')
      : requests.length > 0
      ? t('chat.composer.answerRequest')
      : busy
        ? t('chat.composer.busy', { tool })
        : empty
          ? t(projectChat && !home ? 'chat.composer.placeholderLead' : 'chat.composer.placeholderEmpty')
          : t('chat.composer.placeholder');

  return (
    // The notices and the box below them are one column, spaced as ChatTab
    // spaces what it puts above this one.
    <div className="relative flex flex-col gap-2" data-chat-composer>
      {plan && <TasksBadge plan={plan} />}
      {signedOut ? (
        <ComposerNotice tone="amber" className={nudged ? 'bg-amber-400/25 ring-2 ring-amber-300/80' : undefined}>
          <div className="flex items-center gap-2 text-ui" data-chat-signed-out data-nudged={nudged || undefined}>
            <LogIn className="size-3.5 shrink-0 text-amber-300" />
            <p className="min-w-0 flex-1 break-words leading-relaxed text-amber-100/90">{t('chat.composer.signedOut')}</p>
            <button
              className="flex h-6 shrink-0 items-center gap-1 rounded-md bg-brand-500 px-2.5 text-caption font-medium text-on-brand transition hover:bg-brand-600"
              onClick={() => openSettingsSection('accounts')}
            >
              {t('chat.composer.logIn')}
            </button>
          </div>
        </ComposerNotice>
      ) : asleep && reviewCard ? null : asleep ? (
        <ComposerNotice tone="neutral">
          <div className="flex items-center gap-2 text-ui" data-chat-asleep={asleep.state}>
            {asleep.starting || inFlight ? <LoaderCircle className="size-3.5 shrink-0 animate-spin text-muted" /> : <Moon className="size-3.5 shrink-0 text-muted" />}
            <p className="min-w-0 flex-1 break-words leading-relaxed text-tertiary">{t('chat.composer.asleep', { state: asleep.state, name: agent.name })}</p>
            <button
              className="flex h-6 shrink-0 items-center gap-1 rounded-md bg-brand-500 px-2.5 text-caption font-medium text-on-brand transition hover:bg-brand-600 disabled:opacity-60"
              disabled={asleep.starting || inFlight}
              onClick={asleep.onStart}
            >
              <Play className="size-3" />
              {t('chat.composer.wake', { state: asleep.state })}
            </button>
          </div>
        </ComposerNotice>
      ) : requests.length > 0 && thread ? (
        <PermissionBanner agent={agent} thread={thread} request={requests[0]} count={requests.length} />
      ) : cacheCard ? (
        <CacheCard
          chatRef={agent.ref}
          cache={cacheCard}
          held={held}
          draft={() => {
            // With nothing held, what is in the composer is the message. It
            // leaves both while the choice is made, and comes back if it fails.
            if (held) {
              setHeld(null);
              return held;
            }
            if (text.trim() === '' && images.length === 0) return null;
            const draft = { text: text.trim(), images };
            dictation.stop();
            setText('');
            setImages([]);
            return draft;
          }}
          onChosen={(message) => {
            if (message) onSent();
          }}
          onFailed={(message) => {
            if (message) setHeld(message);
          }}
        />
      ) : session?.limited && !busy ? (
        <ComposerNotice tone="amber">
          <div className="flex items-start gap-2 text-ui">
            <Hourglass className="mt-0.5 size-3.5 shrink-0 text-amber-300" />
            <p className="min-w-0 flex-1 break-words leading-relaxed text-amber-100/90">{limitMessage(session)}</p>
            {spare && (
              <button
                className="h-6 shrink-0 rounded-md px-2 text-caption font-medium text-amber-100 transition hover:bg-amber-400/15"
                disabled={limitRunner.choose.isPending}
                onClick={() => limitRunner.choose.mutate(spare)}
                title={t('chat.limit.switchTip', { tool: aiLabel(spare.tool), account: spare.account })}
                data-limit-switch={spare.account}
              >
                {t('chat.limit.switch', { account: spare.account })}
              </button>
            )}
            <button
              className="h-6 shrink-0 rounded-md px-2 text-caption font-medium text-amber-100 transition hover:bg-amber-400/15"
              disabled={resumeNow.isPending}
              onClick={() => resumeNow.mutate()}
            >
              {t('chat.limit.resumeNow')}
            </button>
          </div>
        </ComposerNotice>
      ) : session?.state === 'error' && !busy ? (
        <ComposerNotice tone="rose">
          <div className="flex items-start gap-2 text-ui">
            <CircleAlert className="mt-0.5 size-3.5 shrink-0 text-rose-300" />
            <p className="min-w-0 flex-1 break-words leading-relaxed text-rose-100/90">{session.error}</p>
            <button className="h-6 shrink-0 rounded-md px-2 text-caption font-medium text-rose-100 transition hover:bg-rose-400/15" disabled={retry.isPending} onClick={() => retry.mutate()}>
              {retry.isPending ? t('chat.composer.starting') : t('chat.composer.startAgain')}
            </button>
          </div>
        </ComposerNotice>
      ) : session?.state === 'starting' && !busy ? (
        <ComposerNotice tone="neutral">
          <div className="flex items-center gap-2 text-ui text-muted">
            <LoaderCircle className="size-3.5 animate-spin" />
            {session.detail || t('chat.composer.startingTool', { tool })}
          </div>
        </ComposerNotice>
      ) : session?.toolsChanged || session?.quietChanged ? (
        // The connectors, or whether leads are quiet, changed since the AI tool started, which reads its
        // MCP servers only then. The daemon restarts it before the next
        // message when it can resume the session; "Reload now" doesn't wait.
        <ComposerNotice tone="neutral">
          <div className="flex items-start gap-2 text-ui" data-chat-tools-changed>
            <Plug className="mt-0.5 size-3.5 shrink-0 text-muted" />
            <p className="min-w-0 flex-1 break-words leading-relaxed text-tertiary">
              {session.toolsChanged
                ? t(session.noResume ? 'chat.composer.toolsChangedNoResume' : 'chat.composer.toolsChanged', { tool })
                : t(session.noResume ? 'chat.composer.quietChangedNoResume' : 'chat.composer.quietChanged', { tool })}
            </p>
            <button
              className="h-6 shrink-0 rounded-md px-2 text-caption font-medium text-title transition hover:bg-white/10 disabled:opacity-50"
              disabled={reloadTools.isPending || toolsReload(session) !== 'ready'}
              onClick={() => reloadTools.mutate()}
            >
              {t('chat.composer.reloadNow')}
            </button>
          </div>
        </ComposerNotice>
      ) : null}

      <div
        onDragOver={onDragOver}
        onDragLeave={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false);
        }}
        onDrop={onDrop}
        className={cn(
          'chat-composer relative z-10 rounded-2xl border border-line-faint bg-composer transition-colors focus-within:border-focus',
          dragging && 'border-brand-400/80 bg-brand-500/5',
        )}
      >
        {dragging && (
          <div className="pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded-2xl text-ui font-medium text-primary">
            <span className="rounded-full bg-overlay px-3 py-1.5 shadow">{t('chat.composer.drop')}</span>
          </div>
        )}
        {commands.length > 0 && (
          <div className="absolute inset-x-2 bottom-full mb-2 overflow-hidden rounded-2xl border border-line-strong bg-overlay p-1 shadow-pop backdrop-blur-xl" role="listbox" aria-label={t('chat.composer.commands')}>
            {commands.map((item, i) => (
              <Fragment key={item.kind === 'skill' ? `skill:${item.skill.name}` : item.command.name}>
                {(i === 0 || commands[i - 1].kind !== item.kind) && commands.some((c) => c.kind === 'skill') && (
                  <p className={cn('px-3 pb-1 text-caption font-medium text-faint', i === 0 ? 'pt-1.5' : 'pt-2.5')}>
                    {item.kind === 'skill' ? t('chat.composer.skills') : t('chat.composer.commandsGroup')}
                  </p>
                )}
                {item.kind === 'skill' ? (
                  <SkillOption skill={item.skill} active={i === highlighted} onPick={() => pick(item)} onHover={() => setHighlighted(i)} />
                ) : (
                  <button
                    role="option"
                    aria-selected={i === highlighted}
                    className={cn('flex w-full items-baseline gap-2.5 rounded-xl px-3 py-2 text-left', i === highlighted && 'bg-surface-raised')}
                    onMouseDown={(event) => {
                      event.preventDefault();
                      pick(item);
                    }}
                    onMouseEnter={() => setHighlighted(i)}
                  >
                    <span className="shrink-0 font-mono text-ui text-primary">/{item.command.name}</span>
                    {item.command.hint && <span className="shrink-0 font-mono text-caption text-faint">{item.command.hint}</span>}
                    <span className="min-w-0 truncate text-caption text-subtle">{item.command.description}</span>
                  </button>
                )}
              </Fragment>
            ))}
          </div>
        )}
        {dollarItems.length > 0 && (
          <div className="absolute inset-x-2 bottom-full mb-2 overflow-hidden rounded-2xl border border-line-strong bg-overlay p-1 shadow-pop backdrop-blur-xl" role="listbox" aria-label={t('chat.composer.skills')}>
            <p className="px-3 pb-1 pt-1.5 text-caption font-medium text-faint">{t('chat.composer.skills')}</p>
            {dollarItems.map((skill, i) => (
              <SkillOption key={skill.name} skill={skill} active={i === dollarHighlighted} onPick={() => pickSkill(skill)} onHover={() => setDollarHighlighted(i)} />
            ))}
          </div>
        )}
        {mentionItems.length > 0 && (
          <div className="absolute inset-x-2 bottom-full mb-2 overflow-hidden rounded-2xl border border-line-strong bg-overlay p-1 shadow-pop backdrop-blur-xl" role="listbox" aria-label={t('chat.composer.mentions')}>
            <p className="px-3 pb-1 pt-1.5 text-caption text-subtle" data-mention-hint>
              {t('chat.composer.mentionHint')}
            </p>
            <div className="max-h-72 overflow-y-auto">
            {mentionItems.map((item, i) => (
              <div key={`${item.kind}:${item.label}`} className={cn('flex items-center rounded-xl', i === mentionHighlighted && 'bg-surface-raised')} onMouseEnter={() => setMentionHighlighted(i)}>
                <button
                  role="option"
                  aria-selected={i === mentionHighlighted}
                  ref={(el) => {
                    if (i === mentionHighlighted) el?.scrollIntoView?.({ block: 'nearest' });
                  }}
                  className="flex min-w-0 flex-1 items-center gap-2 px-3 py-2 text-left"
                  onMouseDown={(event) => {
                    event.preventDefault();
                    pickMention(item);
                  }}
                >
                  {item.kind === 'project' ? <FolderGit2 className="size-3.5 shrink-0 text-subtle" /> : item.kind === 'agent' ? <Bot className="size-3.5 shrink-0 text-subtle" /> : <File className="size-3.5 shrink-0 text-subtle" />}
                  <span className="min-w-0 truncate font-mono text-ui text-primary">{item.label}</span>
                </button>
                {item.kind === 'file' && fileLinks && (
                  <button
                    className={cn('mr-1.5 flex shrink-0 items-center gap-1 rounded-lg px-2 py-1 text-caption text-subtle transition hover:bg-surface-strong hover:text-primary', i !== mentionHighlighted && 'invisible')}
                    aria-label={t('files.link.open', { path: item.insert })}
                    onMouseDown={(event) => {
                      event.preventDefault();
                      fileLinks.open(item.insert);
                    }}
                    data-mention-open
                  >
                    <SquareArrowOutUpRight className="size-3" />
                    {t('files.link.view')}
                    <kbd className="font-sans text-faint">{navigator.platform.startsWith('Mac') ? '⌘↵' : 'Ctrl+↵'}</kbd>
                  </button>
                )}
              </div>
            ))}
            </div>
          </div>
        )}
        {images.length > 0 && (
          <div className="flex flex-wrap gap-2 px-4 pt-3.5" aria-label={t('chat.composer.attached')}>
            {images.map((image) => {
              const remove = () => setImages((current) => current.filter((other) => other.key !== image.key));
              return isElement(image) ? (
                <PickChip key={image.key} pick={image} n={images.filter(isElement).indexOf(image) + 1} onRemove={remove} />
              ) : isFile(image) ? (
                <FileChip key={image.key} name={image.name} size={image.size} mimeType={image.mimeType} onRemove={remove} />
              ) : (
                <ImageThumb key={image.key} src={previewUrl(image)} name={image.name} className="size-14" onRemove={remove} />
              );
            })}
          </div>
        )}
        <div className="px-4 pb-1 pt-3.5">
          <textarea
            ref={area}
            rows={1}
            value={text}
            disabled={disabled}
            placeholder={placeholder}
            aria-label={t('chat.composer.message')}
            onChange={(event) => {
              setText(event.target.value);
              syncCursor(event);
              if (event.target.value.trim()) noteTyping();
            }}
            onKeyDown={onKeyDown}
            onPaste={onPaste}
            onKeyUp={syncCursor}
            onClick={syncCursor}
            onSelect={syncCursor}
            className="block max-h-60 min-h-6 w-full resize-none bg-transparent text-sm leading-relaxed text-primary outline-none placeholder:text-subtle disabled:cursor-not-allowed"
          />
        </div>
        {/* A container, so what the row says folds by the composer's own width
            (a narrow window, or a wide side panel): what to attach and what
            runs the chat at the left, sending at the right. */}
        <div className="@container/composer flex items-center gap-1 px-2 pb-2">
          {sharedBy && !sendTo && (
            <RunOnChip
              owner={sharedBy.owner}
              info={runOnInfo.data}
              chosen={chosenRunOn}
              onChoose={(runOn) => {
                chooseRunOn(agent.ref, runOn);
                area.current?.focus();
              }}
            />
          )}
          <input
            ref={picker}
            type="file"
            multiple
            hidden
            onChange={(event) => {
              choosing.current = false;
              const files = Array.from(event.target.files ?? []);
              event.target.value = '';
              void attach(files);
            }}
          />
          <Tip label={noAttach ?? t('chat.composer.attachTip')}>
            {/* A span, so the reason still shows on a disabled button. */}
            <span className="shrink-0">
              <button
                type="button"
                aria-label={t('chat.composer.attach')}
                disabled={!!noAttach}
                onClick={choose}
                className="flex size-8 items-center justify-center rounded-full text-subtle transition hover:bg-surface-raised hover:text-primary disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent"
              >
                <Paperclip className="size-4" />
              </button>
            </span>
          </Tip>
          <SessionOptions agent={agent} session={session} />
          <div className="ml-auto flex shrink-0 items-center gap-1.5">
            {sendTo && (
              <span className="flex min-w-0 max-w-28 items-center gap-1 text-caption font-medium text-brand-200" title={t('chat.target.sendTo', { name: sendTo })} data-chat-to-agent={sendTo}>
                <ArrowRight className="size-3 shrink-0" />
                <span className="truncate">{sendTo}</span>
              </span>
            )}
            <ContextMeter session={session} />
            {dictation.mode !== 'off' && (
              <Tip
                label={
                  dictation.mode === 'insecure'
                    ? t('chat.composer.micInsecure')
                    : dictation.transcribing
                      ? t('chat.composer.micTranscribing')
                      : dictation.listening
                        ? t('chat.composer.micStop')
                        : dictation.mode === 'setup'
                          ? t('chat.composer.micSetup')
                          : t('chat.composer.micTip')
                }
              >
                {/* The span takes the tap a disabled button won't, since a phone has no hover for the tip. */}
                <span className="shrink-0" onClick={() => dictation.mode === 'insecure' && toast(t('chat.composer.micInsecure'))}>
                  <button
                    type="button"
                    aria-label={dictation.transcribing ? t('chat.composer.micTranscribing') : dictation.listening ? t('chat.composer.micStop') : t('chat.composer.mic')}
                    aria-pressed={dictation.listening}
                    aria-busy={dictation.transcribing}
                    disabled={disabled || dictation.mode === 'insecure' || dictation.transcribing}
                    onClick={dictation.toggle}
                    // The ring grows with the voice while recording for the daemon.
                    style={dictation.listening && dictation.mode === 'daemon' ? { boxShadow: `0 0 0 ${2 + Math.round(dictation.level * 8)}px color-mix(in srgb, var(--color-brand-500) 30%, transparent)` } : undefined}
                    className={cn(
                      'flex size-8 items-center justify-center rounded-full text-subtle transition hover:bg-surface-raised hover:text-primary disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent',
                      dictation.mode === 'insecure' && 'pointer-events-none',
                      dictation.listening && 'bg-brand-500 text-on-brand hover:bg-brand-600 hover:text-on-brand',
                      dictation.listening && dictation.mode !== 'daemon' && 'animate-pulse ring-4 ring-brand-500/30',
                      dictation.transcribing && 'disabled:opacity-100',
                    )}
                  >
                    {dictation.transcribing ? <LoaderCircle className="size-4 animate-spin" /> : <Mic className="size-4" />}
                  </button>
                </span>
              </Tip>
            )}
            {busy && !drafted ? (
              <Tip label={t('common.stop')}>
                <button
                  aria-label={t('chat.composer.stopTurn')}
                  disabled={stop.isPending}
                  // It takes Send's place as a message goes: the second click
                  // of a double click on Send isn't a stop.
                  onClick={(event) => event.detail < 2 && stop.mutate()}
                  className="flex size-8 items-center justify-center rounded-lg bg-rose-500/90 text-white transition-colors hover:bg-rose-500 disabled:opacity-60"
                >
                  <span className="size-2.5 rounded-[3px] bg-white" />
                </button>
              </Tip>
            ) : (
              <div className="flex items-center">
                {busy && <SendMenu intent={sendTo || asleep ? undefined : intent} onIntent={setIntent} tool={tool} onClosed={() => area.current?.focus()} onStop={() => stop.mutate()} stopping={stop.isPending} />}
                <Tip label={signedOut ? t('chat.composer.signInFirst', { tool }) : sendTo ? t('chat.target.sendTo', { name: sendTo }) : busy ? t(sendTips[intent], { tool }) : t('chat.composer.send')}>
                  <button
                    aria-label={t('chat.composer.send')}
                    // Signed out it stays clickable (dimmed), to say why it can't.
                    disabled={!canSend && !signedOut}
                    aria-disabled={!canSend || undefined}
                    onClick={(event) => {
                      submit();
                      // Pressed from the keyboard, it goes as the message does.
                      if (event.detail === 0) area.current?.focus();
                    }}
                    className={cn('flex size-8 items-center justify-center box-action rounded-lg bg-inverted text-on-inverted transition-colors hover:bg-brand-500 hover:text-on-brand disabled:opacity-30', signedOut && 'opacity-30')}
                  >
                    <ArrowUp className="size-4" strokeWidth={2.2} />
                  </button>
                </Tip>
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

type Intent = 'auto' | 'ask' | 'tell';

const intents: { value: Intent; label: MessageKey; tip: MessageKey }[] = [
  { value: 'auto', label: 'chat.composer.intent.auto', tip: 'chat.composer.intent.autoTip' },
  { value: 'ask', label: 'chat.composer.intent.ask', tip: 'chat.composer.intent.askTip' },
  { value: 'tell', label: 'chat.composer.intent.tell', tip: 'chat.composer.intent.tellTip' },
];

const sendTips: Record<Intent, MessageKey> = { auto: 'chat.composer.sendWhileWorking', ask: 'chat.composer.intent.askTip', tell: 'chat.composer.intent.tellTip' };

// SendMenu is the small choice on Send while a turn runs and a message is
// written: Auto, Ask or Tell, and the way to stop the turn, whose button Send
// has taken the place of. With no intent (a message to another agent) it only
// stops.
function SendMenu({ intent, onIntent, tool, onStop, stopping, onClosed }: { intent?: Intent; onIntent: (value: Intent) => void; tool: string; onStop: () => void; stopping: boolean; onClosed: () => void }) {
  const t = useT();
  const current = intents.find((it) => it.value === intent);
  const label = current ? `${t('chat.composer.intent.label')}: ${t(current.label)}` : t('chat.composer.stopTurn');
  return (
    <Menu>
      <MenuTrigger asChild>
        <button
          type="button"
          aria-label={label}
          title={label}
          className="flex h-8 items-center gap-1 rounded-lg px-1.5 text-caption text-subtle transition-colors hover:text-primary data-[state=open]:text-primary"
          data-chat-intent={intent ?? 'none'}
        >
          {current && t(current.label)}
          <ChevronDown className="size-3.5" />
        </button>
      </MenuTrigger>
      <MenuContent
        align="end"
        side="top"
        // Back to the message, which Enter then sends.
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          onClosed();
        }}
        className="w-72 max-w-[calc(100vw-1.5rem)]"
      >
        {current && (
          <>
            {intents.map((it) => (
              <MenuItem key={it.value} role="menuitemradio" aria-checked={it.value === intent} onSelect={() => onIntent(it.value)} hint={it.value === intent ? <Check className="size-3.5 text-brand-300" /> : undefined} data-chat-intent-option={it.value}>
                <span className="grid">
                  <span>{t(it.label)}</span>
                  <span className="text-caption text-subtle">{t(it.tip, { tool })}</span>
                </span>
              </MenuItem>
            ))}
            <MenuSeparator />
          </>
        )}
        <MenuItem icon={CircleStop} disabled={stopping} onSelect={onStop} data-chat-stop-item>
          {t('chat.composer.stopTurn')}
        </MenuItem>
      </MenuContent>
    </Menu>
  );
}

// limitMessage says what a chat stopped by Claude's usage limit is doing about
// it: the raw refusal is already in the conversation, and what you want here is
// whether you have to come back to it yourself. A reset time AgentBox wasn't
// told isn't guessed at — "waiting" is the honest version of it.
function limitMessage(session: T.ChatSession): string {
  if (!session.resumeAt) return translate('chat.limit.reached');
  if (!session.limitedUntil) return translate('chat.limit.waiting');
  return translate('chat.limit.resumes', { time: formatTime(session.resumeAt, { hour: '2-digit', minute: '2-digit' }) });
}

const tones = {
  amber: 'border-amber-300/25 bg-attached-warning/90',
  rose: 'border-rose-400/25 bg-attached-danger/90',
  neutral: 'border-line-strong bg-attached-neutral/90',
};

// ComposerNotice is a card above the composer, as wide as it. It takes no
// margin of its own: the column it is in spaces the cards.
function ComposerNotice({ tone, className, children }: { tone: keyof typeof tones; className?: string; children: ReactNode }) {
  return <div className={cn('animate-slide-up rounded-2xl border px-3.5 pb-2 pt-2.5 backdrop-blur-xl transition-[box-shadow,background-color] duration-300', tones[tone], className)}>{children}</div>;
}

function PermissionBanner({ agent, thread, request, count }: { agent: T.Agent; thread: T.ChatThread; request: T.ChatItem; count: number }) {
  const t = useT();
  const permission = request.permission!;
  const tool = toolOf(thread, permission.callId);
  const answer = useMutation({ mutationFn: (option: string) => api.answerChat(agent.ref, request.id, option), onError: (err) => toast.error(errorMessage(err)) });
  const approval = !!permission.approval;
  const detail = approval ? permission.detail : tool?.command || (tool?.paths?.[0] && relativePath(tool.paths[0], agent.worktree));
  const diffs = permission.diffs?.length ? permission.diffs : tool?.diffs;
  return (
    <ComposerNotice tone="amber">
      <div data-chat-permission={request.id}>
        <div className="flex items-center gap-2 text-caption">
          <ShieldAlert className="size-3.5 shrink-0 text-amber-300" />
          <span className="font-medium text-amber-100">
            {approval ? t(approvalHeading(permission)) : t('chat.permission.asks', { tool: aiLabel(agent.ai), action: tool?.kind ?? '' })}
          </span>
          {count > 1 && <span className="ml-auto text-caption tabular-nums text-amber-200/60">{t('chat.permission.oneOf', { count })}</span>}
        </div>
        <p className="mt-1 break-words text-ui text-primary">{permission.title}</p>
        {permission.secret && <SecretApproval secret={permission.secret} />}
        {detail && approval && !permission.secret && <p className="mt-0.5 break-words text-caption text-muted">{detail}</p>}
        {detail && !approval && !permission.title.includes(detail) && (
          <code className="mt-1 block max-h-20 overflow-auto whitespace-pre-wrap break-all font-mono text-caption text-muted">{detail}</code>
        )}
        {diffs?.length ? (
          <div className="mt-2 overflow-hidden rounded-lg border border-line bg-well">
            {diffs.map((diff, i) => (
              <DiffView key={i} diff={diff} className={approval ? 'max-h-64' : 'max-h-40'} />
            ))}
          </div>
        ) : null}
        <PermissionActions
          options={permission.options}
          agent={agent.title || displayName(agent)}
          action={tool?.kind}
          pending={answer.isPending}
          sending={answer.variables}
          onAnswer={(id) => answer.mutate(id)}
          approveLabel={t('chat.permission.allow')}
          denyLabel={t('chat.permission.deny')}
          planApprove={permission.planApprove}
          keys
        />
      </div>
    </ComposerNotice>
  );
}

// CacheCard asks, once a project chat has sat idle to within a margin of its
// prompt cache's TTL, whether to compact it before the next message re-sends
// the whole context uncached. Compacting runs the same consolidation as the
// chat's Compact action and then sends the held message, if any, in the fresh
// session; sending as it is sends it the way it would have gone anyway.
function CacheCard({
  chatRef,
  cache,
  held,
  draft,
  onChosen,
  onFailed,
}: {
  chatRef: string;
  cache: T.ChatCache;
  held: { text: string; images: Pending[] } | null;
  draft: () => { text: string; images: Pending[] } | null;
  onChosen: (message: { text: string; images: Pending[] } | null) => void;
  onFailed: (message: { text: string; images: Pending[] } | null) => void;
}) {
  const t = useT();
  const now = useNow(1000);
  const choose = useMutation({
    mutationFn: ({ compact, message }: { compact: boolean; message: { text: string; images: Pending[] } | null }) =>
      api.chooseChatCache(chatRef, {
        compact,
        text: message ? withPicks(message.text, message.images.filter(isElement)) : undefined,
        ...(message ? uploads(message.images) : {}),
      }),
    onSuccess: (_, { message }) => onChosen(message),
    onError: (err, { message }) => {
      onFailed(message);
      toast.error(errorMessage(err));
    },
  });
  const pick = (compact: boolean) => choose.mutate({ compact, message: draft() });
  // The third way: leave this session's context where it is, and start the
  // message in a session of its own (lib/sessions.ts), which the tabs then
  // show. A project's chat has sessions, and so does the Home chat.
  const project = chatRef.split('/')[0];
  const sessions = sessionOfRef(chatRef) !== undefined;
  const queryClient = useQueryClient();
  const fresh = useMutation({
    mutationFn: async (message: { text: string; images: Pending[] } | null) => {
      const topic = message ? topicFrom(message.text) : undefined;
      const s = await api.newLeadSession(project, { topic, from: sessionOfRef(chatRef) });
      // Its id may be a deleted session's, whose thread is still held.
      forgetThread(queryClient, s.ref);
      chooseSession(project, s.id);
      requestSessionFocus(s.ref);
      void queryClient.invalidateQueries({ queryKey: ['leadSessions', project] });
      if (message) {
        const u = uploads(message.images);
        await api.sendChat(s.ref, withPicks(message.text, message.images.filter(isElement)), u.images, u.files);
      }
      return s;
    },
    onSuccess: (_, message) => onChosen(message),
    onError: (err, message) => {
      onFailed(message);
      toast.error(errorMessage(err));
    },
  });
  const busy = choose.isPending || fresh.isPending;
  const idle = cache.idleSince ? now - Date.parse(cache.idleSince) : 0;
  const left = cache.expiresAt ? Date.parse(cache.expiresAt) - now : 0;
  const expired = left <= 0;
  const tokens = t('chat.cache.tokens', { n: formatTokens(cache.contextUsed ?? 0) });
  const compacting = choose.isPending && choose.variables?.compact;
  const waiting = held ?? (choose.isPending ? choose.variables?.message : fresh.isPending ? fresh.variables : null);
  return (
    <ComposerNotice tone="amber">
      <div data-chat-cache={expired ? 'expired' : 'expiring'}>
        <div className="flex items-center gap-2 text-caption">
          <Hourglass className="size-3.5 shrink-0 text-amber-300" />
          <span className="font-medium text-amber-100">
            {expired ? t('chat.cache.expired') : t('chat.cache.expires', { span: formatSpan(left) })}
          </span>
          <span className="ml-auto shrink-0 tabular-nums text-caption text-amber-200/60">{t('chat.cache.idle', { span: formatSpan(idle) })}</span>
        </div>
        <p className="mt-1 break-words text-ui leading-relaxed text-amber-100/85">
          {t('chat.cache.resend', { expired: expired ? 'yes' : 'no', tokens })}
        </p>
        {waiting && (
          <p className="mt-1.5 line-clamp-2 break-words rounded-lg bg-black/10 px-2.5 py-1.5 text-ui text-primary" data-chat-cache-held>
            {waiting.text || t('chat.cache.attachments', { count: waiting.images.length })}
          </p>
        )}
        <div className="mt-2.5 flex flex-wrap items-center justify-end gap-1.5">
          {sessions && (
            <button
              disabled={busy}
              onClick={() => fresh.mutate(draft())}
              className="mr-auto flex h-7 items-center gap-1.5 rounded-lg border border-amber-200/20 px-2.5 text-ui text-amber-50 transition hover:bg-amber-200/10 disabled:opacity-50"
              data-chat-cache-new-session
            >
              {fresh.isPending ? <LoaderCircle className="size-3.5 animate-spin" /> : <MessageSquarePlus className="size-3.5" />}
              {t('chat.cache.newSession')}
            </button>
          )}
          <button
            disabled={busy}
            onClick={() => pick(false)}
            className="h-7 rounded-lg border border-amber-200/20 px-2.5 text-ui text-amber-50 transition hover:bg-amber-200/10 disabled:opacity-50"
          >
            {t('chat.cache.sendAnyway')}
          </button>
          <button
            disabled={busy}
            onClick={() => pick(true)}
            className="flex h-7 items-center gap-1.5 rounded-lg bg-amber-300 px-3 text-ui font-medium text-on-bright transition hover:bg-amber-200 disabled:opacity-60"
          >
            {compacting && <LoaderCircle className="size-3.5 animate-spin" />}
            {compacting ? t('chat.cache.compacting') : t('chat.cache.compactAndSend')}
          </button>
        </div>
      </div>
    </ComposerNotice>
  );
}

// formatSpan is a duration as "4m 30s", "1h 5m" or "12s".
function formatSpan(ms: number): string {
  const s = Math.max(0, Math.round(Math.abs(ms) / 1000));
  if (s < 60) return translate('chat.duration.seconds', { s });
  const m = Math.floor(s / 60);
  if (m < 60) return translate('chat.duration.minutes', { m, s: s % 60 });
  return translate('chat.duration.hours', { h: Math.floor(m / 60), m: m % 60 });
}

function TasksBadge({ plan }: { plan: T.ChatPlanEntry[] }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const done = plan.filter((e) => e.status === 'completed').length;
  const finished = done === plan.length;
  const current = plan.find((e) => e.status === 'in_progress') ?? plan.find((e) => e.status === 'pending');
  return (
    <ComposerNotice tone="neutral">
      <button className="flex w-full items-center gap-2 text-left text-caption" aria-expanded={open} onClick={() => setOpen(!open)} data-chat-tasks>
        <ListTodo className="size-3.5 shrink-0 text-muted" />
        <span className="shrink-0 text-subtle">{t('chat.tasks.label')}</span>
        <span className="min-w-0 flex-1 truncate font-medium text-secondary">{finished ? t('chat.tasks.allDone') : current?.content}</span>
        <span className={cn('shrink-0 tabular-nums', finished ? 'text-emerald-400' : 'text-subtle')}>
          {done}/{plan.length}
        </span>
        <span className="hidden shrink-0 gap-0.5 sm:flex">
          {plan.slice(0, 10).map((entry, i) => (
            <span key={i} className={cn('h-[3px] w-2.5 rounded-full', entry.status === 'completed' ? 'bg-emerald-400' : entry.status === 'in_progress' ? 'bg-brand-400' : 'bg-ghost')} />
          ))}
        </span>
        <ChevronDown className={cn('size-3.5 shrink-0 text-subtle transition-transform', open && 'rotate-180')} />
      </button>
      {open && (
        <ol className="mt-2 grid max-h-56 gap-1 overflow-y-auto">
          {plan.map((entry, i) => (
            <li key={i} className="flex items-start gap-2 text-ui leading-relaxed">
              <span className={cn('mt-[3px] flex size-3.5 shrink-0 items-center justify-center', entry.status === 'completed' ? 'text-emerald-400' : entry.status === 'in_progress' ? 'text-brand-300' : 'text-faint')}>
                {entry.status === 'completed' ? <Check className="size-3.5" /> : <span className={cn('size-1.5 rounded-full', entry.status === 'in_progress' ? 'bg-brand-300' : 'border border-faint')} />}
              </span>
              <span className={cn(entry.status === 'completed' ? 'text-subtle line-through decoration-ghost' : entry.status === 'in_progress' ? 'text-primary' : 'text-muted')}>{entry.content}</span>
            </li>
          ))}
        </ol>
      )}
    </ComposerNotice>
  );
}

const modeIcons: Record<string, LucideIcon> = { plan: PencilRuler, auto_review: Sparkles, full_access: LockOpen };

function modeIcon(option: T.ChatOption): LucideIcon {
  if (option.value === 'acceptEdits') return PencilLine;
  return modeIcons[option.choices.find((c) => c.value === option.value)?.kind ?? ''] ?? Lock;
}

// SessionOptions are the tool's settings: the permission mode in a chip of its
// own (ModeChip), so it can always be read, and the rest in the setup chip's
// menu: its model, context window, reasoning effort, Plan, and anything else it
// offers. The context window is AgentBox's own option, not
// the tool's (D91): the daemon only sends it when the model has more than one
// window to choose from, and sends it whether or not a session is running.
function SessionOptions({ agent, session }: { agent: T.Agent; session?: T.ChatSession }) {
  const t = useT();
  const set = useMutation({
    mutationFn: ({ id, value }: { id: string; value: string }) => api.setChatOption(agent.ref, id, value),
    onError: (err) => toast.error(errorMessage(err)),
  });
  // The last confirmed (turn-settled) context size per model value: a size
  // once confirmed survives a later turn's own placeholder reading, so the
  // badge doesn't blink out every time you send a message on a model it
  // already knows. A model with no confirmed reading yet — just switched to,
  // or session.contextSize was cleared for it (see setOptions in chat.go) —
  // still shows nothing until a turn on it actually finishes.
  const confirmed = useRef<Map<string, number>>(new Map());
  const modelValue = session?.options.find((o) => o.category === 'model' && o.type === 'select')?.value;
  if (modelValue && session?.contextSize && !session.turnStartedAt) confirmed.current.set(modelValue, session.contextSize);
  const options = session?.options ?? [];
  const lead = isProjectChat(agent.ref);
  // An agent's chat can switch tool too, at once (RunnerPicker); one used
  // from its terminal has no chat to switch.
  const switchable = lead || agent.interface !== 'cli';
  const runner = useRunner(agent, session, switchable);
  // While the tool starts, its menus haven't arrived: at most the model menu
  // remembered from an earlier chat is here. Say the rest is on its way,
  // rather than leaving a composer that looks like it has nothing to set.
  const loading = session?.state === 'starting' && !options.some((o) => o.category === 'thought_level' || o.category === 'mode');
  const loadingMark = loading && (
    <Tip label={t('chat.options.loadingTip', { tool: aiLabel(agent.ai) })} side="top">
      <span role="status" aria-label={t('chat.options.loading')} className="flex h-7 items-center px-1.5 text-subtle">
        <LoaderCircle className="size-3.5 animate-spin" />
      </span>
    </Tip>
  );
  const find = (category: string) => options.find((o) => o.category === category && o.type === 'select');
  const model = find('model');
  const contextWindow = find('context_window');
  const effort = find('thought_level');
  const mode = find('mode');
  // Plan is a toggle, not one of the mode's choices (internal/chat/plan.go):
  // the chat plans, then runs on the mode chosen.
  const plan = options.find((o) => o.id === ChatOptionPlan && o.type === 'boolean');
  // A mode with one choice, beside Plan, sets nothing.
  const offeredMode = mode && (!plan || mode.choices.length > 1) ? mode : undefined;
  const others = options.filter((o) => o !== model && o !== contextWindow && o !== effort && o !== mode && o !== plan);
  const pick = (option: T.ChatOption) => (value: string) => value !== option.value && set.mutate({ id: option.id, value });
  const contextSize = model ? confirmed.current.get(model.value) : undefined;
  // Before the session has ever started, the model shown is a stored default
  // like "opus" that the adapter resolves on connect (see wanted() in
  // internal/chat/chat.go), and may not literally be on the menu yet. Flagging
  // it "Unavailable" here, for every freshly made agent, would be a false
  // alarm: that badge is for a choice we know was rejected, not one nobody's
  // tried yet.
  const pending = !session || session.state === 'off';
  return (
    <div className="flex min-w-0 items-center gap-0.5">
      <SetupChip
        agent={agent}
        runner={switchable ? runner : undefined}
        model={model}
        contextWindow={contextWindow}
        effort={effort}
        plan={plan}
        others={others}
        contextSize={contextSize}
        pending={pending}
        pick={pick}
      />
      {offeredMode && <ModeChip mode={offeredMode} onPick={pick(offeredMode)} />}
      {loadingMark}
    </div>
  );
}

// ModeChip is the permission mode, beside the setup chip and read at all
// times, the default mode too: its icon and name, opening the choices. In a
// narrow composer it folds to the icon, and its tooltip says the rest.
function ModeChip({ mode, onPick }: { mode: T.ChatOption; onPick: (value: string) => void }) {
  const t = useT();
  const Icon = modeIcon(mode);
  const name = valueName(mode);
  const label = t('chat.options.modeLabel', { mode: name });
  return (
    <Menu>
      <Tip label={label} side="top">
        <MenuTrigger asChild>
          <button
            type="button"
            aria-label={label}
            className={cn(
              'flex h-7 min-w-7 items-center justify-center gap-1.5 rounded-lg px-2 text-ui transition-colors hover:bg-surface hover:text-primary data-[state=open]:bg-surface-raised',
              unavailableValue(mode.choices, mode.value) ? 'text-amber-300' : 'text-muted',
            )}
            data-chat-mode={mode.value}
          >
            <Icon className="size-3.5 shrink-0" />
            <span className="truncate @max-[30rem]/composer:hidden">{name}</span>
            <ChevronDown className="size-3.5 shrink-0 text-faint @max-[30rem]/composer:hidden" />
          </button>
        </MenuTrigger>
      </Tip>
      <MenuContent align="start" side="top" className="max-h-[min(24rem,75dvh)] w-72 max-w-[calc(100vw-1.5rem)] overflow-y-auto">
        <OptionChoices option={mode} onPick={onPick} />
      </MenuContent>
    </Menu>
  );
}

// SetupChip is the composer's control for what runs the chat: the tool and its
// model, read as "Claude Code · Opus". What it is set to is in its menu, a
// submenu each: the AI tool and account, the model, the context window, the
// effort and the tool's other settings, with Plan's toggle last (the permission
// mode is ModeChip's). What the chip adds to the tool and model is only what is
// out of the ordinary: Plan on, and a setting the tool no longer offers.
function SetupChip({
  agent,
  runner,
  model,
  contextWindow,
  effort,
  plan,
  others,
  contextSize,
  pending,
  pick,
}: {
  agent: T.Agent;
  runner?: Runner;
  model?: T.ChatOption;
  contextWindow?: T.ChatOption;
  effort?: T.ChatOption;
  plan?: T.ChatOption;
  others: T.ChatOption[];
  contextSize?: number;
  pending: boolean;
  pick: (option: T.ChatOption) => (value: string) => void;
}) {
  const t = useT();
  const phone = use(PhoneMode);
  // A submenu opens beside its menu, which on a phone, or in a window as
  // narrow, is off the screen's edge: there each opens in the menu's place,
  // with a way back. page is the one open.
  const [narrow, setNarrow] = useState(false);
  const [page, setPage] = useState<string>();
  const menu = useRef<HTMLDivElement>(null);
  const turned = useRef(false);
  useEffect(() => {
    // The row picked is gone with its page: the arrows go on from the menu.
    if (turned.current) menu.current?.focus();
    turned.current = false;
  }, [page]);
  const turn = (to?: string) => {
    turned.current = true;
    setPage(to);
  };
  const tool = runner?.tool ?? agent.ai;
  const toolName = aiLabel(tool);
  const current = model?.choices.find((c) => c.value === model.value);
  const missing = model && !pending ? unavailableValue(model.choices, model.value) : undefined;
  const modelName = model ? (missing ?? (current && choiceName(current)) ?? model.value) : undefined;
  const size = contextWindow ? valueName(contextWindow) : current ? modelHint(current, true, contextSize) : undefined;
  const planning = plan?.value === 'true';
  const marks = [
    ...(planning ? [{ id: 'plan', Icon: PencilRuler, text: t('chat.options.plan'), tone: 'text-brand-200' }] : []),
    ...(effort && unavailableValue(effort.choices, effort.value) ? [{ id: 'effort', Icon: CircleAlert, text: valueName(effort), tone: 'text-amber-300' }] : []),
  ];
  const parts = [toolName, modelName, size, effort && `${effort.name}: ${valueName(effort)}`, planning && t('chat.options.plan')].filter(Boolean).join(' · ');
  const label = t('chat.setup.labelAll', { setup: parts });
  const nothing = !runner && !model && !contextWindow && !effort && !plan && others.length === 0;
  const chip = (
    <span className={cn('flex h-7 min-w-0 items-center gap-1.5 rounded-lg px-2 text-ui [&_svg]:size-4 [&_svg]:shrink-0', missing ? 'text-amber-300' : 'text-muted')}>
      {missing ? <CircleAlert className="text-amber-400" /> : <ToolMark ai={tool} />}
      {runner?.next && <NextTool next={runner.next} />}
      <span className="min-w-0 truncate" data-chat-setup-text>
        {/* Short of room, the tool's mark stands for its name. */}
        <span className={cn(modelName && '@max-[34rem]/composer:hidden')}>
          {toolName}
          {modelName && ' · '}
        </span>
        {modelName}
      </span>
      {marks.map(({ id, Icon, text, tone }) => (
        <span key={id} className={cn('flex min-w-4 items-center gap-1', tone)} data-chat-mark={id}>
          <Icon className="!size-3.5" />
          <span className="truncate @max-[26rem]/composer:hidden">{text}</span>
        </span>
      ))}
      {!nothing && <ChevronDown className="!size-3.5 text-faint" />}
    </span>
  );
  // An agent's chat with nothing to set reads its tool, and opens nothing.
  if (nothing) return chip;

  const items: { id: string; icon: ComponentType<{ className?: string }>; label: string; value?: string; className: string; content: ReactNode }[] = [];
  if (runner) items.push({ id: 'tool', icon: toolIcon(tool), label: t('chat.setup.tool'), value: runner.account ? `${toolName} · ${runner.account}` : toolName, className: 'max-h-[28rem] w-80 overflow-y-auto', content: <RunnerItems runner={runner} /> });
  if (model)
    items.push({
      id: 'model',
      icon: Cpu,
      label: model.name,
      value: modelName,
      className: 'max-h-96 w-72 overflow-y-auto',
      content: (
        <OptionChoices
          option={model}
          onPick={pick(model)}
          contextSize={contextSize}
          // With a context window of its own beside it, a "1M" on the model
          // would contradict a chat compacting at 200k.
          showSizes={!contextWindow}
          treatMissingAsUnavailable={!pending}
          // Only Claude Code has the launch-time channel a named model goes
          // through (see PrepareChatModel). Codex and OpenCode keep their own
          // menus: OpenCode's session/new advertises every model its providers
          // can run, and set_config_option takes any of them.
          allowNaming={agent.ai === 'claude'}
        />
      ),
    });
  const choices = (option: T.ChatOption, id: string, icon: LucideIcon) =>
    items.push({ id, icon, label: option.name, value: valueName(option), className: 'max-h-96 w-72 overflow-y-auto', content: <OptionChoices option={option} onPick={pick(option)} /> });
  if (contextWindow) choices(contextWindow, 'context', Gauge);
  if (effort) choices(effort, effort.id, Brain);
  for (const option of others) {
    if (option.type !== 'boolean') {
      choices(option, option.id, SlidersHorizontal);
      continue;
    }
    const on = { value: 'true', name: t('common.on') };
    const off = { value: 'false', name: t('common.off') };
    items.push({
      id: option.id,
      icon: SlidersHorizontal,
      label: option.name,
      value: option.value === 'true' ? on.name : off.name,
      className: 'w-60',
      content: <OptionChoices option={{ ...option, choices: [on, off] }} onPick={pick(option)} />,
    });
  }
  const open = items.find((it) => it.id === page);
  return (
    <Menu
      onOpenChange={(opening) => {
        if (!opening) return;
        setNarrow(phone || window.innerWidth < 640);
        setPage(undefined);
      }}
    >
      <MenuTrigger asChild>
        <button
          type="button"
          aria-label={label}
          title={runner?.next ? t('chat.runner.nextTip', { tool: aiLabel(runner.next) }) : label}
          className="flex min-w-0 shrink rounded-lg transition-colors hover:bg-surface hover:text-primary data-[state=open]:bg-surface-raised"
          data-chat-setup
          data-runner-picker={runner ? '' : undefined}
        >
          {chip}
        </button>
      </MenuTrigger>
      <MenuContent ref={menu} align="start" side="top" className={narrow ? 'max-h-[75dvh] w-[min(20rem,calc(100vw-1.5rem))] overflow-y-auto' : 'w-72'}>
        {open ? (
          <div data-chat-setup-sub={open.id}>
            <MenuItem
              icon={ChevronLeft}
              onSelect={(event) => {
                event.preventDefault();
                turn();
              }}
              data-chat-setup-back
            >
              {t('common.back')}
            </MenuItem>
            {open.content}
          </div>
        ) : (
          <>
            {!runner && <MenuLabel>{toolName}</MenuLabel>}
            {items.map((it) =>
              narrow ? (
                <MenuItem
                  key={it.id}
                  icon={it.icon}
                  onSelect={(event) => {
                    event.preventDefault();
                    turn(it.id);
                  }}
                  hint={
                    <span className="flex items-center gap-2">
                      <span className="max-w-[10rem] truncate">{it.value}</span>
                      <ChevronRight className="size-3.5 shrink-0" />
                    </span>
                  }
                  data-chat-setup-row={it.id}
                >
                  {it.label}
                </MenuItem>
              ) : (
                <MenuSub key={it.id} icon={it.icon} label={it.label} value={it.value} className={it.className} data-chat-setup-sub={it.id}>
                  {it.content}
                </MenuSub>
              ),
            )}
            {plan && (
              <MenuItem icon={PencilRuler} role="menuitemcheckbox" aria-checked={planning} onSelect={() => pick(plan)(planning ? 'false' : 'true')} hint={planning ? <Check className="size-3.5 text-brand-300" /> : undefined} data-chat-option={plan.id}>
                <span className="grid">
                  <span>{t('chat.options.plan')}</span>
                  <span className="text-caption text-subtle">{t('chat.options.planHint')}</span>
                </span>
              </MenuItem>
            )}
          </>
        )}
      </MenuContent>
    </Menu>
  );
}

// valueName is what a setting is set to, as its menu calls it.
function valueName(option: T.ChatOption): string {
  const current = option.choices.find((c) => c.value === option.value);
  return current ? choiceName(current) : option.value;
}

const toolIcon = (ai: string) => toolMarks[ai] ?? toolMarks.claude;
const toolMarks: Record<string, ComponentType<{ className?: string }>> = Object.fromEntries(
  ['claude', 'codex', 'opencode', 'cursor', 'gemini', 'copilot'].map((ai) => [ai, ({ className }: { className?: string }) => <ToolMark ai={ai} className={className} />]),
);

// A model's context window, e.g. "1M": read from the tool's own option data
// (see contextHint) or, for the model actually running, the size the adapter
// reported after a turn — never invented. Only the model menu carries one.
function ContextBadge({ hint }: { hint: string }) {
  return <span className="shrink-0 rounded-full bg-surface-raised px-1.5 py-px text-caption font-semibold tabular-nums text-muted">{hint}</span>;
}

// modelHint is a choice's context-window badge. The adapter doesn't advertise
// a size per model, only for whichever one is actually running (contextSize,
// from usage_update, once a turn has reported one) — so only the current
// choice can use that authoritative number; every other choice falls back to
// whatever Claude Code states in its own text, which is often nothing.
function modelHint(choice: T.ChatOptionChoice, isCurrent: boolean, contextSize?: number): string | undefined {
  if (isCurrent && contextSize) return contextBadge(contextSize);
  return contextHint(choice);
}

// OptionChoices are a setting's choices as a menu's items, under its name,
// with a search when there are many. The model's carry their context-window
// sizes (contextSize is the current model's last confirmed reading, see
// modelHint and SessionOptions).
function OptionChoices({
  option,
  onPick,
  contextSize,
  showSizes = true,
  treatMissingAsUnavailable = true,
  allowNaming = false,
}: {
  option: T.ChatOption;
  onPick: (value: string) => void;
  contextSize?: number;
  showSizes?: boolean;
  treatMissingAsUnavailable?: boolean;
  allowNaming?: boolean;
}) {
  const t = useT();
  const [query, setQuery] = useState('');
  const isModel = option.category === 'model';
  const sized = isModel && showSizes;
  // A chosen value the tool no longer offers still names itself, and gets a
  // row of its own in the menu: showing the tool's default as though you'd
  // picked it is how agents ran for weeks on a model nobody chose.
  // treatMissingAsUnavailable is false for a session that hasn't started:
  // its value may be an unresolved alias, not a rejection.
  const missing = treatMissingAsUnavailable ? unavailableValue(option.choices, option.value) : undefined;
  const listed = groupChoices(option.choices.filter((c) => matchesQuery(c, query)));
  const groups = isModel ? currentFirst(listed, option.value) : listed;
  const searchable = option.choices.length >= searchThreshold;
  return (
    <>
      <MenuLabel>{option.name}</MenuLabel>
      {searchable && (
        <div className="mb-1 flex items-center gap-2 rounded-lg bg-surface px-2.5 py-1.5">
          <Search className="size-3.5 shrink-0 text-subtle" />
          <input
            autoFocus
            aria-label={t('chat.options.search', { name: option.name.toLowerCase() })}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => e.stopPropagation()}
            placeholder={t('common.search')}
            className="w-full bg-transparent text-ui text-primary placeholder:text-faint focus:outline-none"
          />
        </div>
      )}
      {missing && (
        <MenuItem disabled hint={<Check className="size-3.5 text-amber-300" />}>
          <span className="grid">
            <span className="flex items-center gap-1.5 text-amber-200">
              {missing}
              <span className="shrink-0 rounded-full bg-amber-400/15 px-1.5 py-px text-caption font-medium text-amber-300">{t('chat.options.offMenu')}</span>
            </span>
            <span className="text-caption text-subtle">{t('chat.options.offMenuHint')}</span>
          </span>
        </MenuItem>
      )}
      {groups.map((group, gi) => (
        <div key={group.name || gi}>
          {group.name && (
            <>
              {(gi > 0 || Boolean(missing)) && <MenuSeparator />}
              <MenuLabel>{group.name}</MenuLabel>
            </>
          )}
          {group.choices.map((choice) => {
            const sizeHint = sized ? modelHint(choice, choice.value === option.value, contextSize) : undefined;
            return (
              <MenuItem key={choice.value} onSelect={() => onPick(choice.value)} hint={choice.value === option.value ? <Check className="size-3.5 text-brand-300" /> : undefined}>
                <span className="grid">
                  <span className="flex items-center gap-1.5">
                    {choiceName(choice)}
                    {isRecommended(choice) && <RecommendedBadge />}
                    {sizeHint && <ContextBadge hint={sizeHint} />}
                  </span>
                  {choice.description && <span className="text-caption text-subtle">{choice.description}</span>}
                </span>
              </MenuItem>
            );
          })}
        </div>
      ))}
      {groups.length === 0 && <div className="px-2.5 py-3 text-center text-caption text-subtle">{t('chat.options.noMatch', { query: query.trim() })}</div>}
      {allowNaming && isModel && <ModelByName onPick={onPick} />}
    </>
  );
}

// RecommendedBadge marks the choice the tool itself recommends, so its name
// doesn't have to carry "(recommended)" everywhere it appears.
function RecommendedBadge() {
  const t = useT();
  return <span className="shrink-0 rounded-full bg-brand-400/15 px-1.5 py-px text-caption font-medium text-brand-300">{t('chat.options.recommended')}</span>;
}

// ContextMeter shows how full the context window is, once that starts to matter:
// a sliver of a ring would only look like a spinner.
function ContextMeter({ session }: { session?: T.ChatSession }) {
  const t = useT();
  if (!session?.contextSize) return null;
  const used = session.contextUsed ?? 0;
  const fraction = Math.min(used / session.contextSize, 1);
  if (fraction < 0.2) return null;
  const r = 7;
  const circumference = 2 * Math.PI * r;
  return (
    <Tip label={t('chat.context.used', { used: formatTokens(used), total: formatTokens(session.contextSize) })}>
      <span className="flex size-7 items-center justify-center" aria-label={t('chat.context.label')} data-chat-context>
        <svg viewBox="0 0 18 18" className="size-[18px] -rotate-90">
          <circle cx="9" cy="9" r={r} fill="none" stroke="var(--ab-surface-strong)" strokeWidth="2" />
          <circle
            cx="9"
            cy="9"
            r={r}
            fill="none"
            stroke={fraction > 0.85 ? 'var(--ab-amber-400)' : 'var(--ab-brand-400)'}
            strokeWidth="2"
            strokeLinecap="round"
            strokeDasharray={circumference}
            strokeDashoffset={circumference * (1 - Math.max(fraction, 0.02))}
          />
        </svg>
      </span>
    </Tip>
  );
}

type SlashItem = { kind: 'skill'; skill: ComposerSkill } | { kind: 'command'; command: T.ChatCommand };

// SkillOption is one skill in the composer's menus: its tile, $name and what
// it's for.
function SkillOption({ skill, active, onPick, onHover }: { skill: ComposerSkill; active: boolean; onPick: () => void; onHover: () => void }) {
  return (
    <button
      role="option"
      aria-selected={active}
      data-skill-option={skill.name}
      className={cn('flex w-full items-center gap-2.5 rounded-xl px-2.5 py-1.5 text-left', active && 'bg-surface-raised')}
      onMouseDown={(event) => {
        event.preventDefault();
        onPick();
      }}
      onMouseEnter={onHover}
    >
      <SkillTile name={skill.name} size="sm" />
      <span className="shrink-0 font-mono text-ui text-primary">${skill.name}</span>
      <span className="min-w-0 truncate text-caption text-subtle">{skill.description}</span>
      {skill.org && <OrgMark />}
    </button>
  );
}

// OrgMark says a skill in the menu is the Claude organization's.
function OrgMark() {
  const t = useT();
  return (
    <span className="flex shrink-0 items-center gap-1 text-[11px] text-faint" title={t('skills.org.readOnly')}>
      <Building2 className="size-3.5" /> {t('skills.org.badge')}
    </span>
  );
}
