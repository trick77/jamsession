import { useState, type ReactNode } from "react";
import { deleteSong } from "../api";
import { copy } from "../copy";
import { usePlayer } from "../player";
import { useNavigate } from "../route";

// A quiet action in the bar: one tap asks, the second deletes. While it asks, it takes the place of the bar's other
// actions (children), so the question fits a phone.
export function DeleteSong(props: { songId: string; children: ReactNode }) {
  const navigate = useNavigate();
  const player = usePlayer();
  const [step, setStep] = useState<"idle" | "ask" | "busy" | "failed">("idle");

  const remove = async () => {
    setStep("busy");
    try {
      await deleteSong(props.songId);
      if (player.get().track?.songId === props.songId) player.stop();
      navigate("/");
    } catch (err) {
      console.error(err);
      setStep("failed");
    }
  };

  if (step === "idle") {
    return (
      <>
        <button type="button" className="ghost" onClick={() => setStep("ask")}>
          {copy.remove.action}
        </button>
        {props.children}
      </>
    );
  }
  return (
    <>
      {step === "failed" && (
        <span className="note" role="status">
          {copy.remove.failed}
        </span>
      )}
      <button
        type="button"
        className="ghost danger"
        disabled={step === "busy"}
        onClick={() => void remove()}
      >
        {copy.remove.confirm}
      </button>
      <button
        type="button"
        className="ghost"
        disabled={step === "busy"}
        onClick={() => setStep("idle")}
      >
        {copy.remove.keep}
      </button>
    </>
  );
}
