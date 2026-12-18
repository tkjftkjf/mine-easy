import { useEffect, useState } from 'react'
import { Monitor, Moon, Sun } from 'lucide-react'
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { SidebarMenuButton } from '@/components/ui/sidebar'

type Theme = 'light' | 'dark' | 'system'
const themes = { system: ['시스템', Monitor], light: ['라이트', Sun], dark: ['다크', Moon] } as const

function stored(): Theme {
  try {
    const value = localStorage.getItem('theme')
    return value === 'light' || value === 'dark' ? value : 'system'
  } catch {
    return 'system'
  }
}

export function ThemeMenu() {
  const [theme, setTheme] = useState(stored)
  useEffect(() => {
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    const apply = () => document.documentElement.classList.toggle('dark', theme === 'dark' || (theme === 'system' && media.matches))
    apply()
    try { localStorage.setItem('theme', theme) } catch { /* Private mode keeps the choice for this page only. */ }
    media.addEventListener('change', apply)
    return () => media.removeEventListener('change', apply)
  }, [theme])
  const [label, Icon] = themes[theme]
  return <DropdownMenu>
    <DropdownMenuTrigger asChild>
      <SidebarMenuButton tooltip="테마"><Icon /> 테마: {label}</SidebarMenuButton>
    </DropdownMenuTrigger>
    <DropdownMenuContent side="top" align="start">
      <DropdownMenuRadioGroup value={theme} onValueChange={value => setTheme(value as Theme)}>
        {Object.entries(themes).map(([value, [text, ItemIcon]]) => <DropdownMenuRadioItem key={value} value={value}><ItemIcon /> {text}</DropdownMenuRadioItem>)}
      </DropdownMenuRadioGroup>
    </DropdownMenuContent>
  </DropdownMenu>
}
