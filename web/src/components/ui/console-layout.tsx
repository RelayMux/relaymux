import {
  Alert,
  Avatar,
  Breadcrumb,
  Button,
  Card,
  Dropdown,
  Form,
  Input,
  Layout,
  Menu,
  Typography,
} from "@arco-design/web-react";
import type {
  AlertProps as ArcoAlertProps,
  AvatarProps as ArcoAvatarProps,
  ButtonProps as ArcoButtonProps,
  CardProps as ArcoCardProps,
  DropdownProps as ArcoDropdownProps,
  FormItemProps as ArcoFormItemProps,
  FormProps as ArcoFormProps,
  InputProps as ArcoInputProps,
} from "@arco-design/web-react";
import {
  useCallback,
  type ComponentProps,
  type CSSProperties,
  type KeyboardEvent,
  type ReactNode,
} from "react";

export interface ConsoleNavItem {
  id: string;
  label: string;
  icon: ReactNode;
  group?: string;
}

export function ConsoleLayout({
  hasSider,
  className,
  children,
}: {
  hasSider?: boolean;
  className?: string;
  children: ReactNode;
}) {
  return (
    <Layout hasSider={hasSider} className={className}>
      {children}
    </Layout>
  );
}

export function ConsoleHeader({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return <Layout.Header className={className}>{children}</Layout.Header>;
}

export function ConsoleContent({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return <Layout.Content className={className}>{children}</Layout.Content>;
}

export function ConsoleSider({
  collapsed = false,
  width = 220,
  collapsedWidth = 48,
  className,
  style,
  ariaLabel,
  testId,
  children,
}: {
  collapsed?: boolean;
  width?: number;
  collapsedWidth?: number;
  className?: string;
  style?: CSSProperties;
  ariaLabel: string;
  testId?: string;
  children: ReactNode;
}) {
  const attach = useCallback(
    (node: unknown) => {
      if (!(node instanceof HTMLElement)) return;
      if (testId) node.setAttribute("data-testid", testId);
      node.setAttribute("aria-label", ariaLabel);
    },
    [ariaLabel, testId],
  );

  return (
    <Layout.Sider
      ref={attach}
      collapsed={collapsed}
      width={width}
      collapsedWidth={collapsedWidth}
      trigger={null}
      className={className}
      style={style}
    >
      {children}
    </Layout.Sider>
  );
}

function renderNavItem(item: ConsoleNavItem, activeId: string): ReactNode {
  const active = item.id === activeId;
  return (
    <Menu.Item
      key={item.id}
      aria-label={item.label}
      aria-current={active ? "page" : undefined}
      renderItemInTooltip={() => <span>{item.label}</span>}
    >
      <span className="arco-icon text-[16px]" aria-hidden="true">
        {item.icon}
      </span>
      <span>{item.label}</span>
    </Menu.Item>
  );
}

function handleMenuKeyDown(event: KeyboardEvent<HTMLDivElement>) {
  if (event.altKey || event.ctrlKey || event.metaKey) return;
  if (event.key === " ") {
    const current = document.activeElement;
    if (current instanceof HTMLElement && current.getAttribute("role") === "menuitem") {
      event.preventDefault();
      current.click();
    }
    return;
  }
  if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
  const items = Array.from(
    event.currentTarget.querySelectorAll<HTMLElement>('[role="menuitem"]:not([aria-disabled="true"])'),
  );
  if (items.length === 0) return;
  event.preventDefault();
  const currentIndex = items.indexOf(document.activeElement as HTMLElement);
  let nextIndex = 0;
  if (event.key === "ArrowDown") nextIndex = currentIndex < 0 ? 0 : (currentIndex + 1) % items.length;
  else if (event.key === "ArrowUp") nextIndex = currentIndex <= 0 ? items.length - 1 : currentIndex - 1;
  else if (event.key === "End") nextIndex = items.length - 1;
  items[nextIndex]?.focus();
}

export function ConsoleNavMenu({
  items,
  activeId,
  collapsed = false,
  ariaLabel,
  onSelect,
}: {
  items: ConsoleNavItem[];
  activeId: string;
  collapsed?: boolean;
  ariaLabel: string;
  onSelect: (id: string) => void;
}) {
  const children: ReactNode[] = [];

  if (collapsed) {
    for (const item of items) children.push(renderNavItem(item, activeId));
  } else {
    const groups: { title?: string; items: ConsoleNavItem[] }[] = [];
    for (const item of items) {
      const last = groups[groups.length - 1];
      if (last && last.title === item.group) last.items.push(item);
      else groups.push({ title: item.group, items: [item] });
    }
    groups.forEach((group, index) => {
      if (group.title) {
        children.push(
          <Menu.ItemGroup key={`group-${index}-${group.title}`} title={group.title}>
            {group.items.map((item) => renderNavItem(item, activeId))}
          </Menu.ItemGroup>,
        );
      } else {
        for (const item of group.items) children.push(renderNavItem(item, activeId));
      }
    });
  }

  return (
    <Menu
      mode="vertical"
      levelIndent={0}
      collapse={collapsed}
      selectedKeys={[activeId]}
      aria-label={ariaLabel}
      className="rm-sider-menu"
      onClickMenuItem={(key) => onSelect(key)}
      onKeyDown={handleMenuKeyDown}
    >
      {children}
    </Menu>
  );
}

export function ConsoleBreadcrumb({
  items,
  className,
}: {
  items: string[];
  className?: string;
}) {
  return (
    <Breadcrumb className={className}>
      {items.map((label, index) => (
        <Breadcrumb.Item key={`${index}-${label}`}>{label}</Breadcrumb.Item>
      ))}
    </Breadcrumb>
  );
}

export function ConsoleAvatar({
  size = 32,
  shape = "circle",
  className,
  children,
}: {
  size?: number;
  shape?: ArcoAvatarProps["shape"];
  className?: string;
  children: ReactNode;
}) {
  return (
    <Avatar size={size} shape={shape} className={className}>
      {children}
    </Avatar>
  );
}

export interface ConsoleButtonProps extends ArcoButtonProps {
  testId?: string;
}

export function ConsoleButton({ testId, ...rest }: ConsoleButtonProps) {
  return <Button {...rest} {...(testId ? { "data-testid": testId } : {})} />;
}

export function ConsoleIconButton({
  label,
  icon,
  onClick,
  testId,
  pressed,
  size,
}: {
  label: string;
  icon: ReactNode;
  onClick?: () => void;
  testId?: string;
  pressed?: boolean;
  size?: ArcoButtonProps["size"];
}) {
  return (
    <ConsoleButton
      shape="circle"
      type="secondary"
      size={size}
      icon={icon}
      onClick={() => onClick?.()}
      aria-label={label}
      title={label}
      aria-pressed={pressed}
      testId={testId}
    />
  );
}

export function ConsoleDropdown({
  open,
  onOpenChange,
  droplist,
  position = "br",
  trigger = "click",
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  droplist: ReactNode;
  position?: ArcoDropdownProps["position"];
  trigger?: ArcoDropdownProps["trigger"];
  children: ReactNode;
}) {
  return (
    <Dropdown
      droplist={droplist}
      trigger={trigger}
      position={position}
      popupVisible={open}
      onVisibleChange={onOpenChange}
      unmountOnExit
      triggerProps={{
        escToClose: true,
        clickOutsideToClose: true,
        autoFitPosition: true,
      }}
    >
      {children}
    </Dropdown>
  );
}

export function ConsoleText(props: ComponentProps<typeof Typography.Text>) {
  return <Typography.Text {...props} />;
}

export function ConsoleCard({ testId, ...rest }: ArcoCardProps & { testId?: string }) {
  return <Card {...rest} {...(testId ? { "data-testid": testId } : {})} />;
}

export function ConsoleAlert(props: ArcoAlertProps) {
  return <Alert {...props} />;
}

export function ConsoleForm(props: ArcoFormProps) {
  return <Form {...props} />;
}

export function ConsoleFormItem(props: ArcoFormItemProps) {
  return <Form.Item {...props} />;
}

export function ConsoleField({
  id,
  label,
  children,
}: {
  id: string;
  label: string;
  children: ReactNode;
}) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <label htmlFor={id} className="text-[13px] font-medium text-arco-text-2">
        {label}
      </label>
      {children}
    </div>
  );
}

export function ConsoleInput(props: ArcoInputProps) {
  return <Input {...props} />;
}

export function ConsolePasswordInput(props: ComponentProps<typeof Input.Password>) {
  return <Input.Password {...props} />;
}

export function ConsoleSearchInput({
  testId,
  ...rest
}: ComponentProps<typeof Input.Search> & { testId?: string }) {
  return <Input.Search {...rest} {...(testId ? { "data-testid": testId } : {})} />;
}
