import { Activity, BadgeCheck, Cable, KeyRound, Layers, LayoutDashboard, ScrollText, Server } from 'lucide-react'
import { BrandMark } from '@/components/BrandMark'
import {
  Sidebar,
  SidebarContent,
  SidebarGroup,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from '@/components/ui/sidebar'
import { formatCount } from '@/lib/format'
import { cn } from '@/lib/utils'

export type ConsoleRoute = 'overview' | 'operations' | 'workers' | 'accounts' | 'channels' | 'seats' | 'keys' | 'requests'

interface AppSidebarProps {
  activeRoute: ConsoleRoute
  onNavigate: (route: ConsoleRoute) => void
  workerCount: number
  seatCount: number
  keyCount: number
  pausedSeatCount: number
}

export function AppSidebar({
  activeRoute,
  onNavigate,
  workerCount,
  seatCount,
  keyCount,
  pausedSeatCount,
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
      label: '概览',
      icon: LayoutDashboard,
    },
    {
      id: 'operations',
      label: '运维监控',
      icon: Activity,
    },
    {
      id: 'workers',
      label: '工作实例',
      icon: Server,
      count: workerCount,
    },
    {
      id: 'accounts',
      label: '账号与订阅',
      icon: BadgeCheck,
    },
    {
      id: 'channels',
      label: '渠道与模型',
      icon: Cable,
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
      label: '项目与密钥',
      icon: KeyRound,
      count: keyCount,
    },
    {
      id: 'requests',
      label: '使用日志',
      icon: ScrollText,
    },
  ]

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton
              size="lg"
              tooltip="NoraAPI"
              onClick={() => handleSelect('overview')}
              className="group/brand hover:bg-primary/[0.06] active:bg-primary/[0.1]"
            >
              <BrandMark
                size="md"
                className="size-10 rounded-[13px] shadow-[0_6px_16px_-4px_rgba(113,65,198,0.36)] ring-1 ring-primary/15 transition-transform duration-200 group-hover/brand:scale-[1.03]"
              />
              <span className="truncate text-[1.25rem] leading-none font-bold tracking-[-0.03em] text-foreground group-data-[collapsible=icon]:sr-only">
                NoraAPI
              </span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>

      <SidebarContent>
        <nav aria-label="主导航">
          <SidebarGroup>
            <SidebarMenu>
              {navItems.map((item) => {
                const Icon = item.icon
                const isActive = activeRoute === item.id
                return (
                  <SidebarMenuItem key={item.id}>
                    <SidebarMenuButton
                      isActive={isActive}
                      aria-current={isActive ? 'page' : undefined}
                      tooltip={item.label}
                      onClick={() => handleSelect(item.id)}
                      className="relative"
                    >
                      <Icon
                        className={cn(
                          'transition-colors',
                          isActive ? 'text-primary' : 'text-sidebar-foreground/75',
                        )}
                      />
                      <span className="truncate group-data-[collapsible=icon]:sr-only">
                        {item.label}
                      </span>
                      {item.count !== undefined ? (
                        <span
                          className={cn(
                            'ml-auto inline-flex min-w-6 items-center justify-center rounded-full px-2 py-0.5 text-[11px] leading-none tabular-nums transition-colors group-data-[collapsible=icon]:hidden',
                            isActive
                              ? 'bg-primary/14 font-semibold text-sidebar-accent-foreground'
                              : 'bg-primary/[0.06] font-medium text-sidebar-foreground/75',
                          )}
                        >
                          {item.alert && (
                            <span aria-hidden="true" className="mr-1.5 size-1.5 rounded-full bg-amber-500" />
                          )}
                          {formatCount(item.count)}
                        </span>
                      ) : null}
                      {item.alert ? (
                        <>
                          <span className="sr-only">有订阅暂停</span>
                          <span
                            aria-hidden="true"
                            className="absolute top-2 right-2.5 hidden size-1.5 rounded-full bg-amber-500 group-data-[collapsible=icon]:block"
                          />
                        </>
                      ) : null}
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                )
              })}
            </SidebarMenu>
          </SidebarGroup>
        </nav>
      </SidebarContent>
    </Sidebar>
  )
}
