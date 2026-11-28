// Self-hosted faces (D-019: no external requests). Only the latin and latin-ext
// subsets are imported: Turkish needs latin-ext (ğ ş İ), and the other subsets
// would only add files the app never loads.
//
// Newsreader (display and the marketer's voice) is declared in faces.css
// (opsz + wght, upright only), with Hanken Grotesk, the text face. No slanted
// faces and no width axis.
import './faces.css'
import '@fontsource/ibm-plex-mono/latin-400.css'
import '@fontsource/ibm-plex-mono/latin-500.css'
import '@fontsource/ibm-plex-mono/latin-600.css'
import '@fontsource/ibm-plex-mono/latin-ext-400.css'
import '@fontsource/ibm-plex-mono/latin-ext-500.css'
import '@fontsource/ibm-plex-mono/latin-ext-600.css'
