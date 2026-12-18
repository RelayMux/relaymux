import {
  Card,
  Empty,
  Grid,
  Layout,
  Menu,
  Radio,
  Space,
  Typography,
} from "@arco-design/web-react";
import { Check, Copy, X } from "lucide-react";
import {
  useEffect,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Button } from "./button";

export function DocsLayout({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return <Layout className={cn("min-h-screen", className)}>{children}</Layout>;
}

export function DocsHeaderBar({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return (
    <Layout.Header
      className={cn(
        "z-30 h-auto border-b border-arco-border-2 bg-arco-bg-2 p-0 leading-normal md:sticky md:top-0",
        className,
      )}
    >
      {children}
    </Layout.Header>
  );
}

export function DocsContent({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return (
    <Layout.Content
      className={cn(
        "mx-auto w-full max-w-[1280px] flex-1 px-4 py-4 md:px-6 md:py-6",
        className,
      )}
    >
      {children}
    </Layout.Content>
  );
}

export function DocsFooter({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return (
    <Layout.Footer
      className={cn(
        "mt-8 border-t border-arco-border-2 bg-arco-bg-2 px-4 py-4 md:px-6",
        className,
      )}
    >
      {children}
    </Layout.Footer>
  );
}

export function DocsMenu({
  items,
  activeKey,
  ariaLabel,
  onSelect,
}: {
  items: Array<{ key: string; label: string; href: string }>;
  activeKey: string;
  ariaLabel: string;
  onSelect: (key: string) => void;
}) {
  return (
    <Menu
      mode="horizontal"
      selectedKeys={[activeKey]}
      ellipsis={false}
      aria-label={ariaLabel}
      className="w-full min-w-0"
      onClickMenuItem={(key) => onSelect(key)}
    >
      {items.map((item) => (
        <Menu.Item key={item.key}>
          <a
            href={item.href}
            aria-current={item.key === activeKey ? "page" : undefined}
            className="text-inherit"
            onClick={(event) => {
              if (
                event.metaKey ||
                event.ctrlKey ||
                event.shiftKey ||
                event.altKey
              ) {
                return;
              }
              event.preventDefault();
              onSelect(item.key);
            }}
          >
            {item.label}
          </a>
        </Menu.Item>
      ))}
    </Menu>
  );
}

export function DocsSpace(props: ComponentProps<typeof Space>) {
  return <Space {...props} />;
}

export function DocsRow(props: ComponentProps<typeof Grid.Row>) {
  return <Grid.Row {...props} />;
}

export function DocsCol(props: ComponentProps<typeof Grid.Col>) {
  return <Grid.Col {...props} />;
}

export function DocsRadioGroup(props: ComponentProps<typeof Radio.Group>) {
  return <Radio.Group {...props} />;
}

export function DocsRadio(props: ComponentProps<typeof Radio>) {
  return <Radio {...props} />;
}

export function DocsTitle({
  className,
  heading = 6,
  style,
  children,
  ...rest
}: ComponentProps<typeof Typography.Title>) {
  return (
    <Typography.Title
      {...rest}
      heading={heading}
      style={{ margin: 0, ...style }}
      className={cn(className)}
    >
      {children}
    </Typography.Title>
  );
}

export function DocsText({
  className,
  children,
  ...rest
}: ComponentProps<typeof Typography.Text>) {
  return (
    <Typography.Text {...rest} className={cn(className)}>
      {children}
    </Typography.Text>
  );
}

export function DocsParagraph({
  className,
  style,
  children,
  ...rest
}: ComponentProps<typeof Typography.Paragraph>) {
  return (
    <Typography.Paragraph {...rest} style={{ margin: 0, ...style }} className={cn(className)}>
      {children}
    </Typography.Paragraph>
  );
}

export function DocsCard({
  bordered = true,
  className,
  children,
  ...rest
}: ComponentProps<typeof Card>) {
  return (
    <Card {...rest} bordered={bordered} className={cn("min-w-0 rounded-arco-large border-arco-border-1", className)}>
      {children}
    </Card>
  );
}

export function DocsWorkArea({
  id,
  className,
  children,
}: {
  id?: string;
  className?: string;
  children: ReactNode;
}) {
  return (
    <Card
      id={id}
      bordered
      bodyStyle={{ padding: 0 }}
      className={cn("min-w-0 overflow-hidden rounded-arco-large border-arco-border-1", className)}
    >
      {children}
    </Card>
  );
}

export function DocsEmpty({
  title,
  description,
  className,
}: {
  title: string;
  description: string;
  className?: string;
}) {
  return (
    <Empty
      className={cn("w-full py-4", className)}
      description={
        <div className="flex flex-col items-center gap-1 text-center">
          <h3 className="m-0 text-[14px] font-medium text-arco-text-1">{title}</h3>
          <p className="m-0 max-w-sm text-[13px] text-arco-text-3">{description}</p>
        </div>
      }
    />
  );
}

type CopyState = "idle" | "copied" | "error";

export function DocsCodeBlock({
  code,
  copyLabel,
  copiedLabel,
  copyFailedLabel,
  className,
}: {
  code: string;
  copyLabel?: string;
  copiedLabel?: string;
  copyFailedLabel?: string;
  className?: string;
}) {
  const { t } = useI18n();
  const [copyState, setCopyState] = useState<CopyState>("idle");
  const timerRef = useRef<number | null>(null);
  const resolvedCopyLabel = copyLabel ?? t("common.copy");
  const resolvedCopiedLabel = copiedLabel ?? t("common.copied");
  const resolvedFailedLabel = copyFailedLabel ?? t("common.copyFailed");

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    };
  }, []);

  async function handleCopy() {
    let nextState: CopyState;
    try {
      await navigator.clipboard.writeText(code);
      nextState = "copied";
    } catch {
      nextState = "error";
    }
    setCopyState(nextState);
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setCopyState("idle"), 1600);
  }

  const copied = copyState === "copied";
  const failed = copyState === "error";
  const label = copied
    ? resolvedCopiedLabel
    : failed
      ? resolvedFailedLabel
      : resolvedCopyLabel;

  return (
    <Card
      bordered
      bodyStyle={{ padding: 0 }}
      className={cn("relative min-w-0 overflow-hidden bg-arco-fill-2", className)}
    >
      <div className="absolute top-2 right-2 z-10">
        <Button
          size="sm"
          variant="secondary"
          onClick={handleCopy}
          aria-label={label}
        >
          {copied ? (
            <Check className="h-3.5 w-3.5 text-arco-success-6" />
          ) : failed ? (
            <X className="h-3.5 w-3.5 text-arco-danger-6" />
          ) : (
            <Copy className="h-3.5 w-3.5" />
          )}
          <span aria-live="polite">{label}</span>
        </Button>
      </div>
      <pre
        style={{ margin: 0 }}
        className="overflow-x-auto bg-arco-fill-2 p-3.5 pr-24 text-arco-text-1 tabular-mono"
      >
        <code>{code}</code>
      </pre>
    </Card>
  );
}
