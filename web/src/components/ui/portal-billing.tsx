import { Card, Descriptions, Grid, Space, Typography } from "@arco-design/web-react";
import type { ReactNode } from "react";

export interface BillingPlanQuota {
  label: string;
  value: ReactNode;
}

export function BillingPlanGrid({ children }: { children: ReactNode }) {
  return (
    <Grid.Row gutter={[16, 16]} align="stretch">
      {children}
    </Grid.Row>
  );
}

export function BillingPlanColumn({ children }: { children: ReactNode }) {
  return (
    <Grid.Col xs={24} sm={12} md={8}>
      {children}
    </Grid.Col>
  );
}

export function BillingPlanCard({
  title,
  extra,
  price,
  quotas,
  action,
  "data-testid": testId,
}: {
  title: ReactNode;
  extra?: ReactNode;
  price: ReactNode;
  quotas: BillingPlanQuota[];
  action: ReactNode;
  "data-testid"?: string;
}) {
  return (
    <Card
      data-testid={testId}
      title={title}
      extra={extra}
      bordered
      className="flex h-full min-w-0 flex-col rounded-arco-large border-arco-border-1"
      bodyStyle={{ display: "flex", flexDirection: "column", flex: 1 }}
    >
      <Space direction="vertical" size="medium" className="w-full">
        <Typography.Title heading={4} className="tabular-mono" style={{ margin: 0 }}>
          {price}
        </Typography.Title>
        <Descriptions
          column={1}
          layout="horizontal"
          size="small"
          colon=":"
          data={quotas.map((quota) => ({ label: quota.label, value: quota.value }))}
        />
      </Space>
      <div className="mt-auto pt-3">{action}</div>
    </Card>
  );
}
