-- background.pat for "Refund Request"

on openCard
  set refund to the current record
  set history to query "refund-request"
    where customerId is refund.customerId and id is not refund.id
    order by createdAt desc
    limit 10
  set table "History" to history
  set button "Approve".enabled to refund.status is "pending"
end openCard

on click
  if the target is not button "Approve" then
    pass
  end if

  set refund to the current record
  if refund.status is not "pending" then
    notify "This refund is already " & refund.status
    return
  end if
  if refund.amount > 500 and the user.role is not "manager" then
    notify "Refunds over 500 need a manager"
    return
  end if

  if not confirm("Approve refund of " & refund.amount & "?") then
    return
  end if

  try
    set result to request post "/refunds" from "payments"
      with {orderId: refund.orderId, amount: refund.amount}
    set refund.status to "approved"
    set refund.paymentRef to result.id
    set refund.approvedBy to the user.email
    save refund
    set button "Approve".enabled to false
  catch err
    notify "Payment failed: " & err.message
    return
  end try

  try
    email.send(
      to: refund.customerEmail,
      subject: "Your refund has been approved",
      body: "We have approved a refund of " & format.number(refund.amount, 2)
      & " for order " & refund.orderId & ".",
    )
    notify "Refund approved"
  catch err
    notify "Refund approved, but emailing the customer failed: " & err.message
  end try
end click

on beforeSave
  set refund to the current record
  if refund.status is "approved" and refund.paymentRef is empty then
    throw "Approved refunds need a payment reference"
  end if
end beforeSave

function riskLabel r: record
  set label to ask ai "Rate the fraud risk of this refund" with r
    as one of ["low", "medium", "high"]
  return label
end riskLabel
