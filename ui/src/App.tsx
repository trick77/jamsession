import { useState } from "react";
import { createPlayer, PlayerContext } from "./player";
import { NavigateContext, useRoute } from "./route";
import { SongPage } from "./song/SongPage";
import { Start } from "./Start";

// Two places, one player: the address picks the place, what plays keeps playing across both.
export default function App() {
  const [route, navigate] = useRoute();
  const [player] = useState(createPlayer);
  return (
    <NavigateContext.Provider value={navigate}>
      <PlayerContext.Provider value={player}>
        {route.place === "song" ? (
          <SongPage key={route.id} songId={route.id} />
        ) : (
          <Start />
        )}
      </PlayerContext.Provider>
    </NavigateContext.Provider>
  );
}
