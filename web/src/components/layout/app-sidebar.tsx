import { Clock, KeyRound, Layers, LayoutDashboard, ScrollText, Server } from 'lucide-react'
import { BrandMark } from '@/components/BrandMark'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from '@/components/ui/sidebar'
import { formatCount, formatUptime } from '@/lib/format'
import { cn } from '@/lib/utils'

export type ConsoleRoute = 'overview' | 'workers' | 'seats' | 'keys' | 'requests'

interface AppSidebarProps {
  activeRoute: ConsoleRoute
  onNavigate: (route: ConsoleRoute) => void
  workerCount: number
  seatCount: number
  keyCount: number
  pausedSeatCount: number
  uptimeSeconds: number
}

export function AppSidebar({
  activeRoute,
  onNavigate,
  workerCount,
  seatCount,
  keyCount,
  pausedSeatCount,
  uptimeSeconds,
}: AppSidebarProps) {
  const { isMobile, setOpenMobile } = useSidebar()

  const handleSelect = (route: ConsoleRoute) => {
    onNavigate(route)
    if (isMobile) {
      setOpenMobile(false)
    }
  }

  const navItems: Array<{
    id: ConsoleRoute
    label: string
    icon: typeof LayoutDashboard
    count?: number
    alert?: boolean
  }> = [
    {
      id: 'overview',
      label: '总览',
      icon: LayoutDashboard,
    },
    {
      id: 'workers',
      label: '工作实例',
      icon: Server,
      count: workerCount,
    },
    {
      id: 'seats',
      label: '席位',
      icon: Layers,
      count: seatCount,
      alert: pausedSeatCount > 0,
    },
    {
      id: 'keys',
      label: '密钥',
      icon: KeyRound,
      count: keyCount,
    },
    {
      id: 'requests',
      label: '使用日志',
      icon: ScrollText,
    },
  ]

  const uptimeText = `运行 ${formatUptime(uptimeSeconds)}`

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" tooltip="NoraAPI" onClick={() => handleSelect('overview')}>
              <BrandMark size="sm" className="size-8 rounded-lg" />
              <span className="truncate text-sm font-semibold tracking-tight">NoraAPI</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>

      <SidebarContent>
        <SidebarGroup>
          <SidebarMenu>
            {navItems.map((item) => {
              const Icon = item.icon
              return (
                <SidebarMenuItem key={item.id}>
                  <SidebarMenuButton
                    isActive={activeRoute === item.id}
                    tooltip={item.label}
                    onClick={() => handleSelect(item.id)}
                  >
                    <Icon />
                    <span>{item.label}</span>
                    {item.count !== undefined ? (
                      <span
                        className={cn(
                          'ml-auto text-xs tabular-nums group-data-[collapsible=icon]:hidden',
                          item.alert
                            ? 'font-medium text-amber-600 dark:text-amber-400'
                            : 'text-muted-foreground',
                        )}
                      >
                        {formatCount(item.count)}
                      </span>
                    ) : null}
                  </SidebarMenuButton>
                </SidebarMenuItem>
              )
            })}
          </SidebarMenu>
        </SidebarGroup>
      </SidebarContent>

      <SidebarFooter>
        <div
          title={uptimeText}
          className="flex items-center gap-2 px-2 py-1.5 text-xs text-muted-foreground group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:px-0"
        >
          <Clock className="size-3.5 shrink-0" />
          <span className="truncate tabular-nums group-data-[collapsible=icon]:hidden">
            {uptimeText}
          </span>
        </div>
      </SidebarFooter>
    </Sidebar>
  )
}
