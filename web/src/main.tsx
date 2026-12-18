import { createRoot } from 'react-dom/client'
import { RouterProvider } from '@tanstack/react-router'
import { AppProvider } from './app'
import { router } from './router'
import './style.css'

createRoot(document.getElementById('root')!).render(<AppProvider><RouterProvider router={router} /></AppProvider>)
