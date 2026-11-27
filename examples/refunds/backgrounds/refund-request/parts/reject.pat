on click
  set refund to the current record
  set reason to ask "Why is this refund rejected?"
  if reason is empty then
    return
  end if
  set refund.status to "rejected"
  set refund.reason to reason
  save refund
  notify "Refund rejected"
end click
