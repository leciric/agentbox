// Lucide's icons, hidden from screen readers: every icon in the app sits next
// to a label or inside a labelled control, so none is announced on its own.
// Import icons from here, not from 'lucide-react-native'.
import * as L from 'lucide-react-native';
import type { ComponentProps } from 'react';
import { Platform } from 'react-native';

export type { LucideIcon } from 'lucide-react-native';

// On the web build (react-native-web) the icon is a plain <svg>, which takes
// aria-hidden: React warns about the native props there.
const hiddenProps = Platform.OS === 'web' ? { 'aria-hidden': true } : { accessibilityElementsHidden: true, importantForAccessibility: 'no-hide-descendants' as const };

function hidden(Icon: L.LucideIcon): L.LucideIcon {
  const Hidden = (props: ComponentProps<L.LucideIcon>) => <Icon {...hiddenProps} {...props} />;
  Hidden.displayName = Icon.displayName;
  return Hidden as L.LucideIcon;
}

export const AlarmClock = hidden(L.AlarmClock);
export const ArrowDown = hidden(L.ArrowDown);
export const ArrowLeft = hidden(L.ArrowLeft);
export const ArrowLeftRight = hidden(L.ArrowLeftRight);
export const ArrowRightLeft = hidden(L.ArrowRightLeft);
export const ArrowUp = hidden(L.ArrowUp);
export const Bell = hidden(L.Bell);
export const Bot = hidden(L.Bot);
export const Brain = hidden(L.Brain);
export const CalendarClock = hidden(L.CalendarClock);
export const Check = hidden(L.Check);
export const ChevronDown = hidden(L.ChevronDown);
export const ChevronLeft = hidden(L.ChevronLeft);
export const ChevronRight = hidden(L.ChevronRight);
export const ChevronUp = hidden(L.ChevronUp);
export const Circle = hidden(L.Circle);
export const CircleAlert = hidden(L.CircleAlert);
export const CircleCheck = hidden(L.CircleCheck);
export const CircleDot = hidden(L.CircleDot);
export const CircleMinus = hidden(L.CircleMinus);
export const Clock = hidden(L.Clock);
export const Crown = hidden(L.Crown);
export const Ellipsis = hidden(L.Ellipsis);
export const Eye = hidden(L.Eye);
export const FileDiff = hidden(L.FileDiff);
export const GitMerge = hidden(L.GitMerge);
export const GitPullRequest = hidden(L.GitPullRequest);
export const GitPullRequestClosed = hidden(L.GitPullRequestClosed);
export const GitPullRequestDraft = hidden(L.GitPullRequestDraft);
export const FolderPlus = hidden(L.FolderPlus);
export const Gauge = hidden(L.Gauge);
export const Globe = hidden(L.Globe);
export const Layers = hidden(L.Layers);
export const ListTodo = hidden(L.ListTodo);
export const LogIn = hidden(L.LogIn);
export const LogOut = hidden(L.LogOut);
export const MessageCircleQuestion = hidden(L.MessageCircleQuestion);
export const MessageSquare = hidden(L.MessageSquare);
export const History = hidden(L.History);
export const Images = hidden(L.Images);
export const Minus = hidden(L.Minus);
export const Monitor = hidden(L.Monitor);
export const Moon = hidden(L.Moon);
export const MousePointer2 = hidden(L.MousePointer2);
export const PencilRuler = hidden(L.PencilRuler);
export const Pause = hidden(L.Pause);
export const Pencil = hidden(L.Pencil);
export const Pin = hidden(L.Pin);
export const PinOff = hidden(L.PinOff);
export const Play = hidden(L.Play);
export const Plus = hidden(L.Plus);
export const Download = hidden(L.Download);
export const RotateCcw = hidden(L.RotateCcw);
export const RotateCw = hidden(L.RotateCw);
export const ScanQrCode = hidden(L.ScanQrCode);
export const Search = hidden(L.Search);
export const Server = hidden(L.Server);
export const Settings = hidden(L.Settings);
export const ShieldAlert = hidden(L.ShieldAlert);
export const ShieldCheck = hidden(L.ShieldCheck);
export const ShieldOff = hidden(L.ShieldOff);
export const ShieldX = hidden(L.ShieldX);
export const Smartphone = hidden(L.Smartphone);
export const Sparkles = hidden(L.Sparkles);
export const Square = hidden(L.Square);
export const SquarePen = hidden(L.SquarePen);
export const SquareTerminal = hidden(L.SquareTerminal);
export const Tag = hidden(L.Tag);
export const Target = hidden(L.Target);
export const Terminal = hidden(L.Terminal);
export const Trash2 = hidden(L.Trash2);
export const TriangleAlert = hidden(L.TriangleAlert);
export const Unplug = hidden(L.Unplug);
export const Wifi = hidden(L.Wifi);
export const WifiOff = hidden(L.WifiOff);
export const WrapText = hidden(L.WrapText);
export const Wrench = hidden(L.Wrench);
export const X = hidden(L.X);
