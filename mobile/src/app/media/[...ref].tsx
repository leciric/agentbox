// /media/<project> is every agent's media, /media/<project>/<agent> one's.
import { useLocalSearchParams } from 'expo-router';
import { MediaScreen } from '../../features/media/MediaScreen.tsx';
import { ProjectMediaScreen } from '../../features/media/ProjectMediaScreen.tsx';

export default function Media() {
  const { ref } = useLocalSearchParams<{ ref: string[] }>();
  const [project, agent] = Array.isArray(ref) ? ref : String(ref ?? '').split('/');
  return agent ? <MediaScreen /> : <ProjectMediaScreen project={project} />;
}
