import {
  Alert,
  Card,
  DatePicker,
  Descriptions,
  Divider,
  Empty,
  Form,
  Grid,
  Radio,
  Space,
  Statistic,
  Tag,
  Tooltip,
  Typography,
} from "@arco-design/web-react";
import type { CardProps } from "@arco-design/web-react";
import { cn } from "@/lib/cn";

export {
  Alert,
  Card,
  DatePicker,
  Descriptions,
  Divider,
  Empty,
  Form,
  Grid,
  Radio,
  Space,
  Statistic,
  Tag,
  Tooltip,
  Typography,
};

export type ProCardProps = CardProps;

export function ProCard({
  bordered = true,
  className,
  ...props
}: ProCardProps) {
  return (
    <Card
      bordered={bordered}
      className={cn("min-w-0 rounded-arco-large border-arco-border-1", className)}
      {...props}
    />
  );
}
