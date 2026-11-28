on openCard
  send refresh
end openCard

on refresh
  set pending to query "refund-request"
    where status is "pending"
    order by createdAt desc
  set table "Pending refunds" to pending
  set chart "Pending amounts" to pending
end refresh
