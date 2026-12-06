import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import '@fontsource-variable/fraunces/full-italic.css';
import '@fontsource-variable/fraunces/full.css';
import '@fontsource/jetbrains-mono/400.css';
import '@fontsource/jetbrains-mono/500.css';
import { loadThemePref } from './api/localCredential';
import { isDreamHour } from './lib/voice';
import './styles/vita.css';
import App from './App';

const initialPref = loadThemePref();
const initialTheme =
  initialPref === 'day' ? 'day' : initialPref === 'dream' ? 'dream' : isDreamHour() ? 'dream' : 'day';
document.documentElement.dataset.theme = initialTheme;
const themeMeta = document.querySelector('meta[name="theme-color"]');
if (themeMeta) {
  themeMeta.setAttribute('content', initialTheme === 'dream' ? '#070b15' : '#eef3f9');
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>
);
