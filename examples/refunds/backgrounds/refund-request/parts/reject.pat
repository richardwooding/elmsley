on click
  set refund to the current record
  if refund.status is not "pending" then
    notify "This refund is already " & refund.status
    return
  end if
  set reason to ask "Why is this refund rejected?"
  if reason is empty then
    return
  end if
  set refund.status to "rejected"
  set refund.reason to reason
  save refund
  set button "Approve".enabled to false
  notify "Refund rejected"
end click
