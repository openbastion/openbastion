import { Button, Label, Select, Slider, cn, formActionsClass, hintClass } from "@openbastion/ui";
import { replayControlsClass } from "./replay-classes";
import { useAppTranslation } from "../../shared/i18n";

// The controls of a replay, under its frame (ADR-0088): play or pause, step, position, speed, and
// where the recording stands. The screen owns the state; this shows it and reports a gesture.
export function ReplayControls({
  playing,
  position,
  speed,
  loaded,
  sequence,
  at,
  endText,
  onPlay,
  onStep,
  onSeek,
  onSpeed,
}: {
  playing: boolean;
  position: number;
  speed: number;
  loaded: number;
  sequence: number;
  at: Date;
  endText: string;
  onPlay: () => void;
  onStep: (delta: -1 | 1) => void;
  onSeek: (position: number) => void;
  onSpeed: (speed: number) => void;
}) {
  const { t, i18n } = useAppTranslation();
  return (
    <>
      <div className={cn(formActionsClass, replayControlsClass)}>
        <Button variant="primary" onClick={onPlay}>
          {playing ? t("replay.pause") : t("replay.play")}
        </Button>
        <Button disabled={position === 0} onClick={() => onStep(-1)}>
          {t("replay.previousFrame")}
        </Button>
        <Button disabled={position >= loaded - 1} onClick={() => onStep(1)}>
          {t("replay.nextFrame")}
        </Button>
        <Label>
          {t("replay.position")}
          <Slider min={0} max={loaded - 1} value={position} onChange={(e) => onSeek(Number(e.target.value))} />
        </Label>
        <Label>
          {t("replay.speed")}
          <Select value={speed} onChange={(e) => onSpeed(Number(e.target.value))}>
            <option value={1}>×1</option>
            <option value={2}>×2</option>
            <option value={4}>×4</option>
          </Select>
        </Label>
      </div>
      <p data-slot="hint" className={hintClass} role="status">
        {t("replay.status", { sequence, position: position + 1, loaded })}{" "}
        <time dateTime={at.toISOString()}>{at.toLocaleString(i18n.language)}</time>. {endText}
      </p>
    </>
  );
}
