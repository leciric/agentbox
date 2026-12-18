import { useQuery } from "@tanstack/react-query";
import { FileDiff } from "lucide-react";
import type * as T from "../../shared/api";
import { api } from "../lib/api";
import { useT, type MessageKey } from "../lib/i18n";
import { Button } from "./ui/button";
import { Notice } from "./ui/card";

// What the review warns about: the files a branch adds or changes that make
// AI tools, editors or CI run code (internal/execfiles, which owns the list),
// as the AI Hulud worm does to run a credential stealer. It never blocks a
// merge; the diff of each file is one click away.
const kindLabels: Record<string, MessageKey> = {
  "ai-tool": "review.flagged.kind.aiTool",
  editor: "review.flagged.kind.editor",
  ci: "review.flagged.kind.ci",
  "git-hook": "review.flagged.kind.gitHook",
};

export function useFlaggedFiles(ref: string) {
  return useQuery({
    queryKey: ["flagged-files", ref],
    queryFn: () => api.flaggedFiles(ref),
  });
}

export function FlaggedFiles({
  files,
  onOpenDiff,
}: {
  files: T.FlaggedFile[];
  onOpenDiff: (path: string) => void;
}) {
  const t = useT();
  if (files.length === 0) return null;
  return (
    <Notice tone="warning" className="mx-5 mt-3 shrink-0">
      <div data-review-flagged>
        <p className="font-medium">
          {t("review.flagged.title", { count: files.length })}
        </p>
        <p className="mt-0.5 text-[12.5px] opacity-90">
          {t("review.flagged.body")}
        </p>
        <ul className="mt-2 grid gap-1">
          {files.map((f) => (
            <li
              key={f.path}
              className="flex min-w-0 flex-wrap items-center gap-x-2"
              data-review-flagged-file={f.path}
            >
              <span
                className="min-w-0 truncate font-mono text-[12.5px]"
                title={f.path}
              >
                {f.path}
              </span>
              <span className="text-[11.5px] opacity-80">
                {t(f.added ? "review.flagged.added" : "review.flagged.changed")}{" "}
                · {t(kindLabels[f.kind] ?? "review.flagged.kind.aiTool")}
              </span>
              <Button
                size="sm"
                variant="ghost"
                className="h-6 px-2 text-[12px]"
                onClick={() => onOpenDiff(f.path)}
                data-review-flagged-diff={f.path}
              >
                <FileDiff />
                {t("review.flagged.viewDiff")}
              </Button>
            </li>
          ))}
        </ul>
      </div>
    </Notice>
  );
}

// scrollToFile brings a file's diff into view once the diff has rendered,
// which for a pull request's files waits on the network. An agent's own diff
// shows a file at a time: it picks the file in the list instead.
export function scrollToFile(path: string, tries = 40) {
  const pick = [
    ...document.querySelectorAll<HTMLElement>("[data-review-diff-file]"),
  ].find((e) => e.dataset.reviewDiffFile === path);
  if (pick) return pick.click();
  const el = [
    ...document.querySelectorAll<HTMLElement>("[data-pull-file]"),
  ].find((e) => e.dataset.pullFile === path);
  if (el) return el.scrollIntoView({ block: "start" });
  if (tries > 0) setTimeout(() => scrollToFile(path, tries - 1), 100);
}
