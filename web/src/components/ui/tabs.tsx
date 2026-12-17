import { Tabs as ArcoTabs } from "@arco-design/web-react";
import {
  Children,
  Fragment,
  cloneElement,
  isValidElement,
  type ComponentProps,
  type ComponentType,
  type HTMLAttributes,
  type ReactElement,
  type ReactNode,
} from "react";
import { cn } from "@/lib/cn";
import "./tabs.css";

export interface TabsProps {
  defaultValue?: string;
  value?: string;
  onValueChange?: (value: string) => void;
  className?: string;
  children?: ReactNode;
}

export type TabsListProps = HTMLAttributes<HTMLDivElement>;

export interface TabsTriggerProps extends HTMLAttributes<HTMLButtonElement> {
  value: string;
  disabled?: boolean;
  "data-testid"?: string;
}

export interface TabsContentProps extends HTMLAttributes<HTMLDivElement> {
  value: string;
  "data-testid"?: string;
}

export function TabsList(props: TabsListProps) {
  void props;
  return null;
}

export function TabsTrigger(props: TabsTriggerProps) {
  void props;
  return null;
}

export function TabsContent(props: TabsContentProps) {
  void props;
  return null;
}

interface ParsedTrigger {
  value: string;
  title: ReactNode;
  disabled?: boolean;
  titleClassName?: string;
  titleTestId?: string;
}

interface ParsedContent {
  value: string;
  className?: string;
  testId?: string;
  children?: ReactNode;
}

interface ParseState {
  triggers: ParsedTrigger[];
  contents: Map<string, ParsedContent>;
  ariaLabel?: string;
}

function readTrigger(node: ReactElement): ParsedTrigger {
  const props = node.props as TabsTriggerProps;
  return {
    value: String(props.value),
    title: props.children,
    disabled: props.disabled,
    titleClassName: props.className,
    titleTestId: props["data-testid"],
  };
}

function collectTriggers(node: ReactNode, state: ParseState) {
  Children.forEach(node, (child) => {
    if (!isValidElement(child)) return;
    if (child.type === TabsTrigger) {
      state.triggers.push(readTrigger(child));
      return;
    }
    if (child.type === Fragment) {
      collectTriggers((child.props as { children?: ReactNode }).children, state);
      return;
    }
    const nested = (child.props as { children?: ReactNode }).children;
    if (nested !== undefined) collectTriggers(nested, state);
  });
}

function parseNode(node: ReactNode, state: ParseState): ReactNode {
  return Children.map(node, (child) => {
    if (!isValidElement(child)) return child;
    if (child.type === TabsList) {
      const props = child.props as TabsListProps;
      if (!state.ariaLabel && props["aria-label"]) {
        state.ariaLabel = props["aria-label"];
      }
      collectTriggers(props.children, state);
      return null;
    }
    if (child.type === TabsTrigger) {
      state.triggers.push(readTrigger(child));
      return null;
    }
    if (child.type === TabsContent) {
      const props = child.props as TabsContentProps;
      const value = String(props.value);
      state.contents.set(value, {
        value,
        className: props.className,
        testId: props["data-testid"],
        children: props.children,
      });
      return null;
    }
    if (child.type === Fragment) {
      return parseNode((child.props as { children?: ReactNode }).children, state);
    }
    const childProps = child.props as { children?: ReactNode };
    if (childProps.children !== undefined) {
      return cloneElement(
        child as ReactElement<{ children?: ReactNode }>,
        undefined,
        parseNode(childProps.children, state),
      );
    }
    return child;
  });
}

type ArcoTabsComponentProps = ComponentProps<typeof ArcoTabs> & {
  "aria-label"?: string;
};
const ArcoTabsWithA11y = ArcoTabs as unknown as ComponentType<ArcoTabsComponentProps>;

function renderContent(content: ParsedContent): ReactNode {
  return (
    <div data-testid={content.testId} className={content.className}>
      {content.children}
    </div>
  );
}

function renderTitle(trigger: ParsedTrigger): ReactNode {
  if (!trigger.titleTestId && !trigger.titleClassName) return trigger.title;
  return (
    <span data-testid={trigger.titleTestId} className={trigger.titleClassName}>
      {trigger.title}
    </span>
  );
}

export function Tabs({
  defaultValue,
  value,
  onValueChange,
  className,
  children,
}: TabsProps) {
  const state: ParseState = {
    triggers: [],
    contents: new Map(),
    ariaLabel: undefined,
  };
  const parsed = parseNode(children, state);
  const extras = Children.toArray(parsed);
  const paneElements: ReactNode[] = [];
  const seen = new Set<string>();

  for (const trigger of state.triggers) {
    if (seen.has(trigger.value)) continue;
    seen.add(trigger.value);
    const content = state.contents.get(trigger.value);
    paneElements.push(
      <ArcoTabs.TabPane
        key={trigger.value}
        title={renderTitle(trigger)}
        disabled={trigger.disabled}
      >
        {content ? renderContent(content) : null}
      </ArcoTabs.TabPane>,
    );
  }

  for (const content of state.contents.values()) {
    if (seen.has(content.value)) continue;
    seen.add(content.value);
    paneElements.push(
      <ArcoTabs.TabPane key={content.value} title={content.value}>
        {renderContent(content)}
      </ArcoTabs.TabPane>,
    );
  }

  const tabsNode = (
    <ArcoTabsWithA11y
      {...(value !== undefined
        ? { activeTab: value }
        : defaultValue !== undefined
          ? { defaultActiveTab: defaultValue }
          : {})}
      type="line"
      aria-label={state.ariaLabel}
      className={cn("shared-tabs", extras.length === 0 ? className : undefined)}
      onChange={onValueChange ? (key: string) => onValueChange(key) : undefined}
    >
      {paneElements}
    </ArcoTabsWithA11y>
  );

  if (extras.length === 0) return tabsNode;
  return (
    <div className={className}>
      {extras}
      {tabsNode}
    </div>
  );
}
