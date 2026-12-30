import { createRoot } from 'react-dom/client'
import '@fontsource-variable/manrope'
import './atlas/base.css'
import './atlas/space.css'
import App from './atlas/App'

createRoot(document.getElementById('root')!).render(<App />)
