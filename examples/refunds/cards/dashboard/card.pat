on openCard
  send refresh
end openCard

on refresh
  set table "Pending refunds" to query "refund-request"
    where status is "pending"
    order by createdAt desc
end refresh
