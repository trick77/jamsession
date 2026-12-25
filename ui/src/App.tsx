import { useState } from "react";
import { ArtistPage } from "./artist/ArtistPage";
import { createPlayer, PlayerContext } from "./player";
import { NavigateContext, useRoute, type Route } from "./route";
import { SongPage } from "./song/SongPage";
import { Start } from "./Start";

function Place({ route }: { route: Route }) {
  switch (route.place) {
    case "song":
      return <SongPage key={route.id} songId={route.id} />;
    case "artist":
      return <ArtistPage key={route.id} artistId={route.id} />;
    default:
      return <Start artist={route.artist} />;
  }
}

// Three places, one player: the address picks the place, what plays keeps playing across them.
export default function App() {
  const [route, navigate] = useRoute();
  const [player] = useState(createPlayer);
  return (
    <NavigateContext.Provider value={navigate}>
      <PlayerContext.Provider value={player}>
        <Place route={route} />
      </PlayerContext.Provider>
    </NavigateContext.Provider>
  );
}
